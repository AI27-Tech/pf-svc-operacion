package roster_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	catalogos "github.com/AI27-Tech/pf-pkg-contracts/packages/api-client-go/catalogos"
	eventosv1 "github.com/AI27-Tech/pf-pkg-contracts/packages/api-client-go/eventos/ai27/eventos/v1"
	operclient "github.com/AI27-Tech/pf-pkg-contracts/packages/api-client-go/operacion"
	"github.com/AI27-Tech/pf-pkg-platform-go/outbox"
	"github.com/AI27-Tech/pf-svc-operacion/internal/dbtest"
	"github.com/AI27-Tech/pf-svc-operacion/internal/roster"
	"github.com/AI27-Tech/pf-svc-operacion/migrations"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/encoding/protojson"
)

// atomos es catalogos en memoria: todo vehículo (coche), custodio y cliente que
// se pide existe y está activo.
type atomos struct{}

func (atomos) ObtenerVehiculo(_ context.Context, id catalogos.Id) (*catalogos.Vehiculo, error) {
	return &catalogos.Vehiculo{Id: id, Tipo: catalogos.VehiculoTipoCoche, Estado: catalogos.VehiculoEstadoActiva}, nil
}
func (atomos) ObtenerCustodio(_ context.Context, id catalogos.Id) (*catalogos.Custodio, error) {
	return &catalogos.Custodio{Id: id, Estado: catalogos.CustodioEstadoActivo}, nil
}
func (atomos) ObtenerCliente(_ context.Context, id catalogos.Id) (*catalogos.Cliente, error) {
	return &catalogos.Cliente{Id: id, Estado: catalogos.ClienteEstadoActivo}, nil
}

// sinReservas es la guarda de asignacion sin reservas: corre fn directo.
type sinReservas struct{}

func (sinReservas) SinReservaVigente(ctx context.Context, _ uuid.UUID, fn func(context.Context) error) error {
	return fn(ctx)
}

// reloj es un reloj fijo que la prueba mueve a mano.
type reloj struct {
	mu sync.Mutex
	t  time.Time
}

func (r *reloj) now() time.Time  { r.mu.Lock(); defer r.mu.Unlock(); return r.t }
func (r *reloj) pon(t time.Time) { r.mu.Lock(); r.t = t; r.mu.Unlock() }

var t0 = time.Date(2026, 12, 4, 12, 0, 0, 123456789, time.UTC) // con ns: se trunca a µs

// entorno aplica las migraciones (dos fases) y abre un servicio sobre op_roster
// con search_path=roster, como en producción, más una conexión admin.
func entorno(t *testing.T, ctx context.Context) (*roster.Servicio, *reloj, *pgxpool.Pool) {
	t.Helper()
	dbtest.Serializar(t, ctx)
	admin, cerrar := dbtest.AdminConn(t, ctx)
	defer cerrar()
	aplica := func(f string) {
		sql, err := migrations.FS.ReadFile(f)
		if err != nil {
			t.Fatalf("leer %s: %v", f, err)
		}
		dbtest.Exec(t, ctx, admin, string(sql))
	}
	for fase := 0; fase < 2; fase++ {
		for _, esquema := range migrations.Orden {
			archivos, _ := migrations.ArchivosDe(esquema)
			if fase == 0 {
				aplica(archivos[0])
				continue
			}
			for _, f := range archivos[1:] {
				aplica(f)
			}
		}
	}
	dbtest.Exec(t, ctx, admin, "TRUNCATE roster.unidad_custodio, roster.unidad, roster.outbox CASCADE")

	pool, cerrarPool := dbtest.PoolAs(t, ctx, "op_roster", "roster")
	t.Cleanup(cerrarPool)
	adm, cerrarAdm := dbtest.PoolAs(t, ctx, "postgres", "")
	t.Cleanup(cerrarAdm)
	rl := &reloj{t: t0}
	return roster.NewServicio(pool, atomos{}, sinReservas{}, outbox.NewPublisher()).ConReloj(rl.now), rl, adm
}

func entrada(vehiculo uuid.UUID, custodios ...uuid.UUID) operclient.UnidadEntrada {
	return operclient.UnidadEntrada{VehiculoId: vehiculo, CustodiosIds: custodios}
}

// eventos lee los unidad.cambiada del outbox, en orden de escritura.
func eventos(t *testing.T, ctx context.Context, db *pgxpool.Pool, unidad uuid.UUID) []*eventosv1.UnidadCambiada {
	t.Helper()
	rows, err := db.Query(ctx,
		`SELECT payload::text, tipo, version, agregado_id, sensibilidad FROM roster.outbox WHERE agregado_id = $1 ORDER BY id`, unidad.String())
	if err != nil {
		t.Fatalf("leer outbox: %v", err)
	}
	defer rows.Close()
	var out []*eventosv1.UnidadCambiada
	for rows.Next() {
		var payload, tipo, agregado, sens string
		var version int
		if err := rows.Scan(&payload, &tipo, &version, &agregado, &sens); err != nil {
			t.Fatal(err)
		}
		if tipo != "unidad.cambiada" || version != 1 || agregado != unidad.String() || sens != "amplia" {
			t.Errorf("sobre = %s v%d agregado %s sensibilidad %s", tipo, version, agregado, sens)
		}
		ev := &eventosv1.UnidadCambiada{}
		if err := protojson.Unmarshal([]byte(payload), ev); err != nil {
			t.Fatalf("payload no es un UnidadCambiada: %v (%s)", err, payload)
		}
		out = append(out, ev)
	}
	return out
}

func cambiadaEn(t *testing.T, ctx context.Context, db *pgxpool.Pool, id uuid.UUID) *time.Time {
	t.Helper()
	var c *time.Time
	if err := db.QueryRow(ctx, `SELECT cambiada_en FROM roster.unidad WHERE id = $1`, id).Scan(&c); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestCrearPublicaUnidadCambiada(t *testing.T) {
	ctx := context.Background()
	s, _, db := entorno(t, ctx)
	veh := uuid.New()
	u, err := s.Crear(ctx, entrada(veh, uuid.New()))
	if err != nil {
		t.Fatal(err)
	}
	evs := eventos(t, ctx, db, u.Id)
	if len(evs) != 1 {
		t.Fatalf("eventos = %d, se esperaba 1", len(evs))
	}
	ev := evs[0]
	if ev.UnidadId != u.Id.String() || ev.VehiculoId != veh.String() || !ev.Activa {
		t.Errorf("evento = %v", ev)
	}
	if got, want := ev.CambiadaEn.AsTime(), t0.Truncate(time.Microsecond); !got.Equal(want) {
		t.Errorf("cambiada_en = %v, se esperaba %v (reloj a µs)", got, want)
	}
	if c := cambiadaEn(t, ctx, db, u.Id); c == nil || !c.Equal(ev.CambiadaEn.AsTime()) {
		t.Errorf("roster.unidad.cambiada_en = %v, debe coincidir con el evento", c)
	}
}

func TestCrearInactivaPublicaActivaFalsaExplicita(t *testing.T) {
	ctx := context.Background()
	s, _, db := entorno(t, ctx)
	no := false
	in := entrada(uuid.New(), uuid.New())
	in.Activa = &no
	u, err := s.Crear(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	var crudo string
	if err := db.QueryRow(ctx, `SELECT payload::text FROM roster.outbox WHERE agregado_id = $1`, u.Id.String()).Scan(&crudo); err != nil {
		t.Fatal(err)
	}
	if want := `"activa": false`; !strings.Contains(crudo, want) {
		t.Errorf("payload %s debe llevar %s explícito", crudo, want)
	}
}

func TestModificarVehiculoPublica(t *testing.T) {
	ctx := context.Background()
	s, rl, db := entorno(t, ctx)
	u, _ := s.Crear(ctx, entrada(uuid.New(), uuid.New()))
	nuevo := uuid.New()
	rl.pon(t0.Add(time.Minute))
	if _, err := s.Modificar(ctx, u.Id, operclient.UnidadModificacion{VehiculoId: &nuevo}); err != nil {
		t.Fatal(err)
	}
	evs := eventos(t, ctx, db, u.Id)
	if len(evs) != 2 || evs[1].VehiculoId != nuevo.String() || !evs[1].Activa {
		t.Fatalf("eventos = %v", evs)
	}
	if !evs[1].CambiadaEn.AsTime().Equal(t0.Add(time.Minute).Truncate(time.Microsecond)) {
		t.Errorf("cambiada_en = %v", evs[1].CambiadaEn.AsTime())
	}
	// Mismo vehículo: no es un cambio.
	if _, err := s.Modificar(ctx, u.Id, operclient.UnidadModificacion{VehiculoId: &nuevo}); err != nil {
		t.Fatal(err)
	}
	if n := len(eventos(t, ctx, db, u.Id)); n != 2 {
		t.Errorf("repetir el mismo vehículo publicó: eventos = %d", n)
	}
}

func TestDesactivarYReactivarPublican(t *testing.T) {
	ctx := context.Background()
	s, rl, db := entorno(t, ctx)
	u, _ := s.Crear(ctx, entrada(uuid.New(), uuid.New()))
	no, si := false, true
	rl.pon(t0.Add(time.Minute))
	if _, err := s.Modificar(ctx, u.Id, operclient.UnidadModificacion{Activa: &no}); err != nil {
		t.Fatal(err)
	}
	rl.pon(t0.Add(2 * time.Minute))
	if _, err := s.Modificar(ctx, u.Id, operclient.UnidadModificacion{Activa: &si}); err != nil {
		t.Fatal(err)
	}
	evs := eventos(t, ctx, db, u.Id)
	if len(evs) != 3 || evs[1].Activa || !evs[2].Activa {
		t.Fatalf("activa por evento = %v, se esperaba [true false true]", evs)
	}
	// Activar una unidad ya activa no es un cambio.
	if _, err := s.Modificar(ctx, u.Id, operclient.UnidadModificacion{Activa: &si}); err != nil {
		t.Fatal(err)
	}
	if n := len(eventos(t, ctx, db, u.Id)); n != 3 {
		t.Errorf("activar una unidad activa publicó: eventos = %d", n)
	}
}

func TestSoloCustodiosOClienteNoPublica(t *testing.T) {
	ctx := context.Background()
	s, rl, db := entorno(t, ctx)
	u, _ := s.Crear(ctx, entrada(uuid.New(), uuid.New()))
	antes := cambiadaEn(t, ctx, db, u.Id)

	rl.pon(t0.Add(time.Hour))
	otros := []uuid.UUID{uuid.New(), uuid.New()}
	cli := uuid.New()
	if _, err := s.Modificar(ctx, u.Id, operclient.UnidadModificacion{CustodiosIds: &otros}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Modificar(ctx, u.Id, operclient.UnidadModificacion{ClienteId: &cli}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Modificar(ctx, u.Id, operclient.UnidadModificacion{ClienteId: &roster.QuitarCliente}); err != nil {
		t.Fatal(err)
	}
	if n := len(eventos(t, ctx, db, u.Id)); n != 1 {
		t.Errorf("custodios/cliente publicaron: eventos = %d, se esperaba 1 (el de la creación)", n)
	}
	if c := cambiadaEn(t, ctx, db, u.Id); !c.Equal(*antes) {
		t.Errorf("cambiada_en se movió de %v a %v por un cambio de custodios o cliente", antes, c)
	}
}

func TestCambiadaEnEstrictamenteCrecienteConRelojFijoOAtrasado(t *testing.T) {
	ctx := context.Background()
	s, rl, db := entorno(t, ctx)
	u, _ := s.Crear(ctx, entrada(uuid.New(), uuid.New()))
	no, si := false, true
	// Reloj fijo, y luego atrasado: cada cambio sube 1 µs sobre el anterior.
	pasos := []operclient.UnidadModificacion{{Activa: &no}, {Activa: &si}, {Activa: &no}}
	for i, p := range pasos {
		if i == 2 {
			rl.pon(t0.Add(-time.Hour))
		}
		if _, err := s.Modificar(ctx, u.Id, p); err != nil {
			t.Fatal(err)
		}
	}
	evs := eventos(t, ctx, db, u.Id)
	if len(evs) != 4 {
		t.Fatalf("eventos = %d", len(evs))
	}
	base := t0.Truncate(time.Microsecond)
	for i, ev := range evs {
		if want := base.Add(time.Duration(i) * time.Microsecond); !ev.CambiadaEn.AsTime().Equal(want) {
			t.Errorf("evento %d: cambiada_en = %v, se esperaba %v", i, ev.CambiadaEn.AsTime(), want)
		}
	}
	// El instante guardado es el del último evento (la siguiente base).
	if c := cambiadaEn(t, ctx, db, u.Id); !c.Equal(evs[3].CambiadaEn.AsTime()) {
		t.Errorf("cambiada_en guardada = %v", c)
	}
}

func TestRepublicarUsaElCambiadaEnOriginalYEsIdempotente(t *testing.T) {
	ctx := context.Background()
	s, rl, db := entorno(t, ctx)
	u, _ := s.Crear(ctx, entrada(uuid.New(), uuid.New()))
	// Unidad anterior a la migración 0005: sin cambiada_en.
	vieja := uuid.New()
	if _, err := db.Exec(ctx, `INSERT INTO roster.unidad (id, tipo, vehiculo_id, activa) VALUES ($1, 'patrulla', $2, false)`, vieja, uuid.NewString()); err != nil {
		t.Fatal(err)
	}

	rl.pon(t0.Add(24 * time.Hour))
	if n, err := s.Republicar(ctx); err != nil || n != 2 {
		t.Fatalf("Republicar = %d, %v", n, err)
	}
	// Con cambiada_en: se republica el original, no now().
	evs := eventos(t, ctx, db, u.Id)
	if len(evs) != 2 || !evs[1].CambiadaEn.AsTime().Equal(evs[0].CambiadaEn.AsTime()) {
		t.Fatalf("republicación de la unidad con historia: %v", evs)
	}
	// Sin cambiada_en: el instante de la republicación inicial, y queda guardado.
	primera := t0.Add(24 * time.Hour).Truncate(time.Microsecond)
	evs = eventos(t, ctx, db, vieja)
	if len(evs) != 1 || !evs[0].CambiadaEn.AsTime().Equal(primera) || evs[0].Activa {
		t.Fatalf("republicación inicial de la unidad sin dato: %v", evs)
	}
	if c := cambiadaEn(t, ctx, db, vieja); c == nil || !c.Equal(primera) {
		t.Fatalf("cambiada_en guardada = %v", c)
	}

	// Segunda corrida, mucho después: mismos cambiada_en, nada se mueve.
	rl.pon(t0.Add(48 * time.Hour))
	if n, err := s.Republicar(ctx); err != nil || n != 2 {
		t.Fatalf("segunda Republicar = %d, %v", n, err)
	}
	for _, id := range []uuid.UUID{u.Id, vieja} {
		evs := eventos(t, ctx, db, id)
		ultimo, primero := evs[len(evs)-1], evs[0]
		if !ultimo.CambiadaEn.AsTime().Equal(cambiadaEn(t, ctx, db, id).UTC()) {
			t.Errorf("unidad %s: la republicación movió cambiada_en", id)
		}
		if ultimo.VehiculoId != primero.VehiculoId || ultimo.Activa != primero.Activa {
			t.Errorf("unidad %s: el estado republicado cambió", id)
		}
	}
	// Un cambio real posterior sale con cambiada_en mayor que la republicación.
	si := true
	rl.pon(t0)
	if _, err := s.Modificar(ctx, vieja, operclient.UnidadModificacion{Activa: &si}); err != nil {
		t.Fatal(err)
	}
	evs = eventos(t, ctx, db, vieja)
	if !evs[len(evs)-1].CambiadaEn.AsTime().After(primera) {
		t.Errorf("un cambio posterior debe superar a la republicación: %v", evs[len(evs)-1].CambiadaEn.AsTime())
	}
}

func TestWorkerRepublicaAlArrancarYEsperaACtx(t *testing.T) {
	ctx := context.Background()
	s, _, db := entorno(t, ctx)
	u, _ := s.Crear(ctx, entrada(uuid.New(), uuid.New()))

	w := roster.NuevoWorkerRepublicacion(s, time.Hour)
	cctx, cancel := context.WithCancel(ctx)
	hecho := make(chan error, 1)
	go func() { hecho <- w.Run(cctx) }()

	deadline := time.Now().Add(10 * time.Second)
	for len(eventos(t, ctx, db, u.Id)) < 2 {
		if time.Now().After(deadline) {
			t.Fatal("el worker no republicó al arrancar")
		}
		time.Sleep(20 * time.Millisecond)
	}
	// Ready pasa después de que Republicar vuelve, un instante tras el último evento.
	for w.Ready(ctx) != nil {
		if time.Now().After(deadline) {
			t.Fatalf("Ready no pasó tras republicar: %v", w.Ready(ctx))
		}
		time.Sleep(20 * time.Millisecond)
	}
	select {
	case err := <-hecho:
		t.Fatalf("el worker terminó antes de cancelar: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	if n := len(eventos(t, ctx, db, u.Id)); n != 2 {
		t.Errorf("el worker republicó más de una vez: eventos = %d", n)
	}
	cancel()
	if err := <-hecho; err != nil {
		t.Errorf("Run al cancelar: %v", err)
	}
}

// Un fallo al publicar revierte el cambio entero: el evento va en la misma tx.
func TestFalloDelOutboxRevierteElCambio(t *testing.T) {
	ctx := context.Background()
	s, _, db := entorno(t, ctx)
	u, _ := s.Crear(ctx, entrada(uuid.New(), uuid.New()))
	if _, err := db.Exec(ctx, `ALTER TABLE roster.outbox RENAME TO outbox_rota`); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = db.Exec(ctx, `ALTER TABLE roster.outbox_rota RENAME TO outbox`) }()
	no := false
	if _, err := s.Modificar(ctx, u.Id, operclient.UnidadModificacion{Activa: &no}); err == nil {
		t.Fatal("Modificar debía fallar sin outbox")
	}
	var activa bool
	if err := db.QueryRow(ctx, `SELECT activa FROM roster.unidad WHERE id = $1`, u.Id).Scan(&activa); err != nil || !activa {
		t.Errorf("el cambio no se revirtió (activa=%v, err=%v)", activa, err)
	}
	if _, err := s.Crear(ctx, entrada(uuid.New(), uuid.New())); err == nil {
		t.Fatal("Crear debía fallar sin outbox")
	}
	var n int
	_ = db.QueryRow(ctx, `SELECT count(*) FROM roster.unidad`).Scan(&n)
	if n != 1 {
		t.Errorf("unidades = %d, la creación fallida no debe dejar fila", n)
	}
}
