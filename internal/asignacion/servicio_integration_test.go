package asignacion_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	operclient "github.com/AI27-Tech/pf-pkg-contracts/packages/api-client-go/operacion"
	platformerrors "github.com/AI27-Tech/pf-pkg-platform-go/errors"
	"github.com/AI27-Tech/pf-pkg-platform-go/outbox"
	"github.com/AI27-Tech/pf-svc-operacion/internal/asignacion"
	"github.com/AI27-Tech/pf-svc-operacion/internal/dbtest"
	"github.com/AI27-Tech/pf-svc-operacion/migrations"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// prepara aplica TODAS las migraciones de operacion en dos fases (todos los 0001
// de estructura/roles primero, luego el resto por esquema), de modo que
// op_asignacion exista con su excepción de GRANT sobre viajes/auditoria/roster.
// Devuelve el servicio sobre un pool de op_asignacion con search_path=viajes
// (para que el Publisher de outbox resuelva viajes.outbox sin calificar).
func prepara(t *testing.T, ctx context.Context) *asignacion.Servicio {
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
	// Fase 1: 0001 de cada esquema (crea esquemas y roles).
	for _, esquema := range migrations.Orden {
		archivos, err := migrations.ArchivosDe(esquema)
		if err != nil || len(archivos) == 0 {
			t.Fatalf("archivos de %s: %v", esquema, err)
		}
		aplica(archivos[0])
	}
	// Fase 2: 0002.. de cada esquema (grants cruzados y tablas posteriores).
	for _, esquema := range migrations.Orden {
		archivos, _ := migrations.ArchivosDe(esquema)
		for _, f := range archivos[1:] {
			aplica(f)
		}
	}
	// Datos limpios en los esquemas que toca la prueba.
	dbtest.Exec(t, ctx, admin,
		"TRUNCATE viajes.viaje, viajes.transicion_viaje, viajes.outbox, asignacion.asignacion_viaje, asignacion.reserva_recurso, asignacion.historia_asignacion, auditoria.registro_auditoria")

	pool, cerrarPool := dbtest.PoolAs(t, ctx, "op_asignacion", "viajes")
	t.Cleanup(cerrarPool)
	return asignacion.NewServicio(pool, outbox.NewPublisher())
}

// sembrarViaje inserta un viaje directamente (la creación vive en el paquete
// viajes; aquí solo se necesita un viaje en el estado dado para asignarlo).
func sembrarViaje(t *testing.T, ctx context.Context, estado string, conFecha bool) operclient.Id {
	t.Helper()
	admin, cerrar := dbtest.AdminConn(t, ctx)
	defer cerrar()
	id := uuid.New()
	var fecha any
	if conFecha {
		fecha = time.Now().Add(24 * time.Hour).UTC()
	}
	dbtest.Exec(t, ctx, admin, "SET search_path TO viajes")
	if _, err := admin.Exec(ctx,
		`INSERT INTO viajes.viaje (id, estado, cliente_id, origen, fecha_hora_servicio, creado_en, nacio_de_solicitud)
		 VALUES ($1, $2, $3, 'Origen', $4, now(), false)`,
		id, estado, uuid.New(), fecha,
	); err != nil {
		t.Fatalf("sembrar viaje: %v", err)
	}
	return id
}

// unidad siembra una unidad activa en el roster y devuelve su id: Asignar y
// Reasignar solo reservan unidades del roster.
func unidad(t *testing.T, ctx context.Context) operclient.Id {
	t.Helper()
	return unidadCon(t, ctx, true)
}

// unidadCon siembra una moto del roster con el `activa` dado.
func unidadCon(t *testing.T, ctx context.Context, activa bool) operclient.Id {
	t.Helper()
	admin, cerrar := dbtest.AdminConn(t, ctx)
	defer cerrar()
	id := uuid.New()
	if _, err := admin.Exec(ctx, `INSERT INTO roster.unidad (id, tipo, vehiculo_id, activa) VALUES ($1, 'moto', $2, $3)`,
		id, uuid.NewString(), activa); err != nil {
		t.Fatalf("sembrar unidad: %v", err)
	}
	return id
}

func contar(t *testing.T, ctx context.Context, sql string, args ...any) int {
	t.Helper()
	admin, cerrar := dbtest.AdminConn(t, ctx)
	defer cerrar()
	var n int
	if err := admin.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
		t.Fatalf("contar: %v", err)
	}
	return n
}

func estadoDe(t *testing.T, ctx context.Context, id operclient.Id) string {
	t.Helper()
	admin, cerrar := dbtest.AdminConn(t, ctx)
	defer cerrar()
	var e string
	if err := admin.QueryRow(ctx, "SELECT estado FROM viajes.viaje WHERE id=$1", id).Scan(&e); err != nil {
		t.Fatalf("estado de viaje: %v", err)
	}
	return e
}

func TestAsignarEscolta(t *testing.T) {
	ctx := context.Background()
	svc := prepara(t, ctx)

	viajeID := sembrarViaje(t, ctx, "APROBADO", true)
	u1, u2 := unidad(t, ctx), unidad(t, ctx)

	out, err := svc.Asignar(ctx, viajeID, operclient.AsignacionEntrada{UnidadesIds: []operclient.Id{u1, u2}}, "actor-1")
	if err != nil {
		t.Fatalf("Asignar: %v", err)
	}
	if len(out.Unidades) != 2 {
		t.Errorf("unidades en respuesta: got %d, want 2", len(out.Unidades))
	}
	if out.ViajeId != viajeID {
		t.Errorf("viaje_id en respuesta: got %v, want %v", out.ViajeId, viajeID)
	}
	// La respuesta afirma el estado tras la reserva (tracer.20): ASIGNADO.
	if out.Estado != operclient.ASIGNADO {
		t.Errorf("estado en respuesta: got %q, want ASIGNADO", out.Estado)
	}

	// El viaje quedó ASIGNADO.
	if e := estadoDe(t, ctx, viajeID); e != "ASIGNADO" {
		t.Errorf("estado del viaje: got %q, want ASIGNADO", e)
	}
	// Dos reservas, un evento viaje.asignado, un registro de auditoría.
	if n := contar(t, ctx, "SELECT count(*) FROM asignacion.reserva_recurso r JOIN asignacion.asignacion_viaje a ON a.id=r.asignacion_id WHERE a.viaje_id=$1", viajeID); n != 2 {
		t.Errorf("reservas: got %d, want 2", n)
	}
	if n := contar(t, ctx, "SELECT count(*) FROM viajes.outbox WHERE tipo='viaje.asignado' AND agregado_id=$1", viajeID.String()); n != 1 {
		t.Errorf("viaje.asignado en outbox: got %d, want 1", n)
	}
	if n := contar(t, ctx, "SELECT count(*) FROM auditoria.registro_auditoria WHERE viaje_id=$1 AND modulo='asignacion'", viajeID.String()); n != 1 {
		t.Errorf("registro de auditoría: got %d, want 1", n)
	}
}

func TestAsignarUnidadYaReservadaEsConflicto(t *testing.T) {
	ctx := context.Background()
	svc := prepara(t, ctx)

	u := unidad(t, ctx) // misma unidad para ambos viajes (ventanas solapadas por misma fecha)

	v1 := sembrarViaje(t, ctx, "APROBADO", true)
	if _, err := svc.Asignar(ctx, v1, operclient.AsignacionEntrada{UnidadesIds: []operclient.Id{u}}, "a"); err != nil {
		t.Fatalf("primera asignación: %v", err)
	}

	v2 := sembrarViaje(t, ctx, "APROBADO", true)
	_, err := svc.Asignar(ctx, v2, operclient.AsignacionEntrada{UnidadesIds: []operclient.Id{u}}, "a")
	if err == nil {
		t.Fatal("asignar la misma unidad en ventana solapada debió fallar (409)")
	}
	// Atomicidad: el segundo viaje NO quedó ASIGNADO y no dejó rastros.
	if e := estadoDe(t, ctx, v2); e != "APROBADO" {
		t.Errorf("v2 debió seguir APROBADO tras el conflicto, está en %q", e)
	}
	if n := contar(t, ctx, "SELECT count(*) FROM asignacion.asignacion_viaje WHERE viaje_id=$1", v2); n != 0 {
		t.Errorf("v2 no debió dejar asignación tras el rollback, hay %d", n)
	}
	if n := contar(t, ctx, "SELECT count(*) FROM viajes.outbox WHERE tipo='viaje.asignado' AND agregado_id=$1", v2.String()); n != 0 {
		t.Errorf("v2 no debió emitir viaje.asignado tras el rollback, hay %d", n)
	}
}

func TestAsignarRequiereAprobado(t *testing.T) {
	ctx := context.Background()
	svc := prepara(t, ctx)

	vCancelado := sembrarViaje(t, ctx, "CANCELADO_POR_CLIENTE", true)
	if _, err := svc.Asignar(ctx, vCancelado, operclient.AsignacionEntrada{UnidadesIds: []operclient.Id{unidad(t, ctx)}}, "a"); err == nil {
		t.Error("asignar un viaje no APROBADO debió fallar")
	}

	if _, err := svc.Asignar(ctx, uuid.New(), operclient.AsignacionEntrada{UnidadesIds: []operclient.Id{unidad(t, ctx)}}, "a"); err == nil {
		t.Error("asignar un viaje inexistente debió fallar")
	}

	// Sin unidades → inválido.
	vAprobado := sembrarViaje(t, ctx, "APROBADO", true)
	if _, err := svc.Asignar(ctx, vAprobado, operclient.AsignacionEntrada{UnidadesIds: nil}, "a"); err == nil {
		t.Error("asignar sin unidades debió fallar")
	}
}

// asignaViaje siembra un viaje APROBADO y lo asigna con las unidades dadas,
// dejándolo ASIGNADO. Devuelve el id del viaje. Base para probar la reasignación.
func asignaViaje(t *testing.T, ctx context.Context, svc *asignacion.Servicio, unidades ...operclient.Id) operclient.Id {
	t.Helper()
	viajeID := sembrarViaje(t, ctx, "APROBADO", true)
	if _, err := svc.Asignar(ctx, viajeID, operclient.AsignacionEntrada{UnidadesIds: unidades}, "actor-1"); err != nil {
		t.Fatalf("asignación previa: %v", err)
	}
	return viajeID
}

func TestReasignarEscolta(t *testing.T) {
	ctx := context.Background()
	svc := prepara(t, ctx)

	u1, u2, u3 := unidad(t, ctx), unidad(t, ctx), unidad(t, ctx)
	viajeID := asignaViaje(t, ctx, svc, u1, u2)

	out, err := svc.Reasignar(ctx, viajeID, operclient.ReasignacionEntrada{
		UnidadesIds: []operclient.Id{u3}, Motivo: "u1 averiada",
	}, "actor-2")
	if err != nil {
		t.Fatalf("Reasignar: %v", err)
	}
	if len(out.Unidades) != 1 || out.Unidades[0].UnidadId != u3 {
		t.Errorf("escolta resultante: got %+v, want [u3]", out.Unidades)
	}
	// La respuesta afirma el estado actual, que la reasignación no cambia (tracer.20).
	if out.Estado != operclient.ASIGNADO {
		t.Errorf("estado en respuesta: got %q, want ASIGNADO", out.Estado)
	}

	// El estado del viaje NO cambia: sigue ASIGNADO.
	if e := estadoDe(t, ctx, viajeID); e != "ASIGNADO" {
		t.Errorf("reasignar no debe cambiar el estado: got %q, want ASIGNADO", e)
	}
	// Una sola asignación vigente (la nueva); la anterior quedó liberada.
	if n := contar(t, ctx, "SELECT count(*) FROM asignacion.asignacion_viaje WHERE viaje_id=$1 AND liberada_en IS NULL", viajeID); n != 1 {
		t.Errorf("asignaciones vigentes: got %d, want 1", n)
	}
	if n := contar(t, ctx, "SELECT count(*) FROM asignacion.asignacion_viaje WHERE viaje_id=$1 AND liberada_en IS NOT NULL", viajeID); n != 1 {
		t.Errorf("asignaciones liberadas: got %d, want 1", n)
	}
	// La reserva vigente es solo u3 (las de u1/u2 se borraron al liberar).
	if n := contar(t, ctx, "SELECT count(*) FROM asignacion.reserva_recurso r JOIN asignacion.asignacion_viaje a ON a.id=r.asignacion_id WHERE a.viaje_id=$1 AND a.liberada_en IS NULL", viajeID); n != 1 {
		t.Errorf("reservas vigentes: got %d, want 1", n)
	}
	// Un evento viaje.reasignado y un registro de auditoría de la reasignación.
	if n := contar(t, ctx, "SELECT count(*) FROM viajes.outbox WHERE tipo='viaje.reasignado' AND agregado_id=$1", viajeID.String()); n != 1 {
		t.Errorf("viaje.reasignado en outbox: got %d, want 1", n)
	}
	if n := contar(t, ctx, "SELECT count(*) FROM asignacion.historia_asignacion WHERE viaje_id=$1 AND accion='reasignar'", viajeID); n != 1 {
		t.Errorf("historia de reasignación: got %d, want 1", n)
	}
}

// Reusar una unidad de la escolta anterior en la reasignación debe funcionar:
// la reserva vieja se liberó, así que no choca contra la exclusión GiST.
func TestReasignarPuedeConservarUnidad(t *testing.T) {
	ctx := context.Background()
	svc := prepara(t, ctx)

	u1, u2 := unidad(t, ctx), unidad(t, ctx)
	viajeID := asignaViaje(t, ctx, svc, u1)

	if _, err := svc.Reasignar(ctx, viajeID, operclient.ReasignacionEntrada{
		UnidadesIds: []operclient.Id{u1, u2}, Motivo: "sumar una unidad",
	}, "a"); err != nil {
		t.Fatalf("reasignar conservando u1 debió funcionar: %v", err)
	}
}

func TestReasignarSinAsignacionVigenteEsConflicto(t *testing.T) {
	ctx := context.Background()
	svc := prepara(t, ctx)

	// Viaje APROBADO pero nunca asignado: no hay nada que reasignar.
	vAprobado := sembrarViaje(t, ctx, "APROBADO", true)
	if _, err := svc.Reasignar(ctx, vAprobado, operclient.ReasignacionEntrada{
		UnidadesIds: []operclient.Id{unidad(t, ctx)}, Motivo: "x",
	}, "a"); err == nil {
		t.Error("reasignar un viaje sin asignación vigente debió fallar")
	}

	// Viaje inexistente.
	if _, err := svc.Reasignar(ctx, uuid.New(), operclient.ReasignacionEntrada{
		UnidadesIds: []operclient.Id{unidad(t, ctx)}, Motivo: "x",
	}, "a"); err == nil {
		t.Error("reasignar un viaje inexistente debió fallar")
	}

	// Sin motivo → inválido (aunque haya asignación vigente).
	viajeID := asignaViaje(t, ctx, svc, unidad(t, ctx))
	if _, err := svc.Reasignar(ctx, viajeID, operclient.ReasignacionEntrada{
		UnidadesIds: []operclient.Id{unidad(t, ctx)}, Motivo: "  ",
	}, "a"); err == nil {
		t.Error("reasignar sin motivo debió fallar")
	}
}

func TestReasignarViajeTerminalEsConflicto(t *testing.T) {
	ctx := context.Background()
	svc := prepara(t, ctx)

	// Un viaje que llegó a asignarse y luego cerró: no se reasigna.
	viajeID := asignaViaje(t, ctx, svc, unidad(t, ctx))
	admin, cerrar := dbtest.AdminConn(t, ctx)
	defer cerrar()
	if _, err := admin.Exec(ctx, "UPDATE viajes.viaje SET estado='CERRADO' WHERE id=$1", viajeID); err != nil {
		t.Fatalf("cerrar viaje: %v", err)
	}

	if _, err := svc.Reasignar(ctx, viajeID, operclient.ReasignacionEntrada{
		UnidadesIds: []operclient.Id{unidad(t, ctx)}, Motivo: "tarde",
	}, "a"); err == nil {
		t.Error("reasignar un viaje terminal debió fallar")
	}
}

// Si la reserva de la nueva escolta choca (unidad ocupada por otro viaje en la
// ventana), toda la reasignación revierte: la asignación ORIGINAL sigue vigente
// y sin liberar. Es el invariante atómico de la operación.
func TestReasignarConflictoRevierteAsignacionOriginal(t *testing.T) {
	ctx := context.Background()
	svc := prepara(t, ctx)

	u1 := unidad(t, ctx)
	viajeA := asignaViaje(t, ctx, svc, u1)

	// Otro viaje ocupa u2 en la misma ventana (misma fecha de servicio).
	u2 := unidad(t, ctx)
	_ = asignaViaje(t, ctx, svc, u2)

	// Reasignar A a u2 debe chocar (u2 ya reservada) y revertir todo.
	_, err := svc.Reasignar(ctx, viajeA, operclient.ReasignacionEntrada{
		UnidadesIds: []operclient.Id{u2}, Motivo: "intento fallido",
	}, "a")
	if err == nil {
		t.Fatal("reasignar a una unidad ocupada debió fallar (409)")
	}

	// La asignación original de A sigue vigente y con su reserva de u1.
	if n := contar(t, ctx, "SELECT count(*) FROM asignacion.asignacion_viaje WHERE viaje_id=$1 AND liberada_en IS NULL", viajeA); n != 1 {
		t.Errorf("la asignación original de A debió seguir vigente, vigentes=%d", n)
	}
	if n := contar(t, ctx, "SELECT count(*) FROM asignacion.asignacion_viaje WHERE viaje_id=$1", viajeA); n != 1 {
		t.Errorf("A no debió ganar una asignación nueva tras el rollback, total=%d", n)
	}
	if n := contar(t, ctx, "SELECT count(*) FROM asignacion.reserva_recurso r JOIN asignacion.asignacion_viaje a ON a.id=r.asignacion_id WHERE a.viaje_id=$1 AND a.liberada_en IS NULL AND r.unidad_id=$2", viajeA, u1); n != 1 {
		t.Errorf("la reserva original de u1 debió sobrevivir al rollback, got %d", n)
	}
	if n := contar(t, ctx, "SELECT count(*) FROM viajes.outbox WHERE tipo='viaje.reasignado' AND agregado_id=$1", viajeA.String()); n != 0 {
		t.Errorf("no debió emitirse viaje.reasignado tras el rollback, got %d", n)
	}
}

// TestEscoltaDelViaje: obtenerAsignacion devuelve las unidades de la asignación
// vigente con su tipo, vehículo y custodios del roster; un viaje sin asignación
// devuelve unidades vacío (no nil, para que el JSON sea []), y tras reasignar
// solo aparece la escolta nueva.
func TestEscoltaDelViaje(t *testing.T) {
	ctx := context.Background()
	svc := prepara(t, ctx)
	admin, cerrar := dbtest.AdminConn(t, ctx)
	defer cerrar()
	dbtest.Exec(t, ctx, admin, "TRUNCATE roster.unidad_custodio, roster.unidad")

	u1, u2, u3 := uuid.New(), uuid.New(), uuid.New()
	v1, v2, v3 := uuid.New(), uuid.New(), uuid.New()
	c1, c2, c3, c4 := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	for _, u := range []struct {
		id, vehiculo uuid.UUID
		tipo         string
		custodios    []uuid.UUID
	}{{u1, v1, "patrulla", []uuid.UUID{c1, c2}}, {u2, v2, "moto", []uuid.UUID{c3}}, {u3, v3, "moto", []uuid.UUID{c4}}} {
		if _, err := admin.Exec(ctx, `INSERT INTO roster.unidad (id, tipo, vehiculo_id) VALUES ($1, $2, $3)`,
			u.id, u.tipo, u.vehiculo.String()); err != nil {
			t.Fatalf("sembrar unidad: %v", err)
		}
		for _, c := range u.custodios {
			if _, err := admin.Exec(ctx, `INSERT INTO roster.unidad_custodio (unidad_id, custodio_id) VALUES ($1, $2)`,
				u.id, c.String()); err != nil {
				t.Fatalf("sembrar custodio: %v", err)
			}
		}
	}

	sinAsignar := sembrarViaje(t, ctx, "APROBADO", true)
	e, err := svc.Escolta(ctx, sinAsignar)
	if err != nil || e.Unidades == nil || len(e.Unidades) != 0 {
		t.Fatalf("viaje sin asignación: %+v err %v; quiere unidades [] sin error", e, err)
	}

	viajeID := sembrarViaje(t, ctx, "APROBADO", true)
	if _, err := svc.Asignar(ctx, viajeID, operclient.AsignacionEntrada{UnidadesIds: []operclient.Id{u1, u2}}, "actor-1"); err != nil {
		t.Fatalf("Asignar: %v", err)
	}
	e, err = svc.Escolta(ctx, viajeID)
	if err != nil {
		t.Fatalf("Escolta: %v", err)
	}
	if e.ViajeId != viajeID || len(e.Unidades) != 2 {
		t.Fatalf("escolta: %+v; quiere 2 unidades del viaje %s", e, viajeID)
	}
	got := map[uuid.UUID]operclient.Unidad{e.Unidades[0].Id: e.Unidades[0], e.Unidades[1].Id: e.Unidades[1]}
	p, m := got[u1], got[u2]
	if p.Tipo == nil || *p.Tipo != operclient.Patrulla || p.VehiculoId != v1 || len(p.CustodiosIds) != 2 || !p.Activa {
		t.Fatalf("unidad patrulla: %+v; quiere patrulla, vehículo %s, 2 custodios, activa", p, v1)
	}
	if m.Tipo == nil || *m.Tipo != operclient.Moto || m.VehiculoId != v2 || len(m.CustodiosIds) != 1 || m.CustodiosIds[0] != c3 {
		t.Fatalf("unidad moto: %+v; quiere moto, vehículo %s, custodio %s", m, v2, c3)
	}

	if _, err := svc.Reasignar(ctx, viajeID, operclient.ReasignacionEntrada{UnidadesIds: []operclient.Id{u3}, Motivo: "cambio de patrulla"}, "actor-1"); err != nil {
		t.Fatalf("Reasignar: %v", err)
	}
	e, err = svc.Escolta(ctx, viajeID)
	if err != nil || len(e.Unidades) != 1 || e.Unidades[0].Id != u3 {
		t.Fatalf("tras reasignar: %+v err %v; quiere solo la unidad %s", e, err, u3)
	}
}

// TestSinReservaVigente: la guarda de edición del roster (DEC-142 #5) corre la
// edición sin reserva, y mientras la edición no termina una asignación de esa
// misma unidad espera el candado (no reserva en medio). Con la reserva hecha en
// un viaje no terminal la guarda responde 409 unidad_con_reserva_vigente sin
// correr la edición; con el viaje terminal, la deja pasar.
func TestSinReservaVigente(t *testing.T) {
	ctx := context.Background()
	svc := prepara(t, ctx)
	u := unidad(t, ctx)
	viajeID := sembrarViaje(t, ctx, "APROBADO", true)

	dentro, soltar := make(chan struct{}), make(chan struct{})
	guarda := make(chan error, 1)
	go func() {
		guarda <- svc.SinReservaVigente(ctx, u, func(context.Context) error {
			close(dentro)
			<-soltar
			return nil
		})
	}()
	<-dentro
	asignado := make(chan error, 1)
	go func() {
		_, err := svc.Asignar(ctx, viajeID, operclient.AsignacionEntrada{UnidadesIds: []operclient.Id{u}}, "actor-1")
		asignado <- err
	}()
	select {
	case err := <-asignado:
		close(soltar) // suelta la guarda para que el Cleanup pueda cerrar el pool
		<-guarda
		t.Fatalf("Asignar terminó (err %v) con la edición del roster en curso; debió esperar el candado", err)
	case <-time.After(300 * time.Millisecond):
	}
	close(soltar)
	if err := <-guarda; err != nil {
		t.Fatalf("guarda sin reserva: %v", err)
	}
	if err := <-asignado; err != nil {
		t.Fatalf("Asignar tras la edición: %v", err)
	}

	corrio := false
	err := svc.SinReservaVigente(ctx, u, func(context.Context) error { corrio = true; return nil })
	if platformerrors.CodigoDe(err) != "unidad_con_reserva_vigente" || corrio {
		t.Fatalf("con reserva vigente: err %v, corrió %v; quiere 409 unidad_con_reserva_vigente sin correr", err, corrio)
	}

	admin, cerrar := dbtest.AdminConn(t, ctx)
	defer cerrar()
	dbtest.Exec(t, ctx, admin, "UPDATE viajes.viaje SET estado='CERRADO' WHERE id='"+viajeID.String()+"'")
	if err := svc.SinReservaVigente(ctx, u, func(context.Context) error { corrio = true; return nil }); err != nil || !corrio {
		t.Fatalf("viaje terminal: err %v, corrió %v; quiere sin error y corrida", err, corrio)
	}
}

// TestAsignarSoloUnidadesActivasDelRoster: Asignar y Reasignar solo reservan
// unidades del roster activas. Una unidad inexistente es 400 y una desactivada
// 409, sin dejar asignación ni mover el viaje. La escolta de un viaje con una
// reserva cuya unidad desapareció del roster es error, no se omite.
func TestAsignarSoloUnidadesActivasDelRoster(t *testing.T) {
	ctx := context.Background()
	svc := prepara(t, ctx)

	viajeID := sembrarViaje(t, ctx, "APROBADO", true)
	_, err := svc.Asignar(ctx, viajeID, operclient.AsignacionEntrada{UnidadesIds: []operclient.Id{unidad(t, ctx), uuid.New()}}, "a")
	if platformerrors.AsCategory(err) != platformerrors.CategoryValidacion {
		t.Errorf("asignar una unidad inexistente: err %v; quiere 400", err)
	}
	_, err = svc.Asignar(ctx, viajeID, operclient.AsignacionEntrada{UnidadesIds: []operclient.Id{unidadCon(t, ctx, false)}}, "a")
	if platformerrors.AsCategory(err) != platformerrors.CategoryConflicto {
		t.Errorf("asignar una unidad desactivada: err %v; quiere 409", err)
	}
	if e := estadoDe(t, ctx, viajeID); e != "APROBADO" {
		t.Errorf("tras los rechazos el viaje debió seguir APROBADO, está en %q", e)
	}
	if n := contar(t, ctx, "SELECT count(*) FROM asignacion.asignacion_viaje WHERE viaje_id=$1", viajeID); n != 0 {
		t.Errorf("los rechazos no debieron dejar asignación, hay %d", n)
	}

	u := unidad(t, ctx)
	asignado := asignaViaje(t, ctx, svc, u)
	_, err = svc.Reasignar(ctx, asignado, operclient.ReasignacionEntrada{UnidadesIds: []operclient.Id{uuid.New()}, Motivo: "x"}, "a")
	if platformerrors.AsCategory(err) != platformerrors.CategoryValidacion {
		t.Errorf("reasignar a una unidad inexistente: err %v; quiere 400", err)
	}
	_, err = svc.Reasignar(ctx, asignado, operclient.ReasignacionEntrada{UnidadesIds: []operclient.Id{unidadCon(t, ctx, false)}, Motivo: "x"}, "a")
	if platformerrors.AsCategory(err) != platformerrors.CategoryConflicto {
		t.Errorf("reasignar a una unidad desactivada: err %v; quiere 409", err)
	}
	if n := contar(t, ctx, "SELECT count(*) FROM asignacion.reserva_recurso WHERE unidad_id=$1", u); n != 1 {
		t.Errorf("la escolta original debió seguir reservada, reservas=%d", n)
	}

	admin, cerrar := dbtest.AdminConn(t, ctx)
	defer cerrar()
	dbtest.Exec(t, ctx, admin, "DELETE FROM roster.unidad WHERE id='"+u.String()+"'")
	if _, err := svc.Escolta(ctx, asignado); err == nil {
		t.Error("escolta con una unidad reservada fuera del roster: sin error; quiere error")
	}
}

// tallaTx hace fallar el DELETE de reservas: simula una liberación que revienta
// a medias para probar que la cancelación y la liberación son atómicas.
type tallaTx struct{ pgx.Tx }

func (t tallaTx) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	if strings.Contains(sql, "DELETE FROM asignacion.reserva_recurso") {
		return pgconn.CommandTag{}, errors.New("falla inyectada")
	}
	return t.Tx.Exec(ctx, sql, args...)
}

type tallaPool struct{ p *pgxpool.Pool }

func (b tallaPool) Begin(ctx context.Context) (pgx.Tx, error) {
	tx, err := b.p.Begin(ctx)
	return tallaTx{tx}, err
}

// TestConLiberacionEsAtomica: DEC-157 #3. Si la liberación falla, el cambio de
// estado de fn no queda; si fn falla, la asignación sigue vigente.
func TestConLiberacionEsAtomica(t *testing.T) {
	ctx := context.Background()
	svc := prepara(t, ctx)
	viajeID := sembrarViaje(t, ctx, "APROBADO", true)
	if _, err := svc.Asignar(ctx, viajeID, operclient.AsignacionEntrada{UnidadesIds: []operclient.Id{unidad(t, ctx)}}, "a"); err != nil {
		t.Fatalf("Asignar: %v", err)
	}
	cancela := func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE viajes.viaje SET estado='CANCELADO_POR_CLIENTE' WHERE id=$1`, viajeID)
		return err
	}
	vigentes := func() int {
		return contar(t, ctx, `SELECT count(*) FROM asignacion.asignacion_viaje WHERE viaje_id=$1 AND liberada_en IS NULL`, viajeID)
	}

	pool, cerrar := dbtest.PoolAs(t, ctx, "op_asignacion", "viajes")
	defer cerrar()
	malo := asignacion.NewServicio(tallaPool{pool}, outbox.NewPublisher())
	if err := malo.ConLiberacion(ctx, viajeID, "m", cancela); err == nil {
		t.Fatal("la liberación inyectada debía fallar")
	}
	if e := estadoDe(t, ctx, viajeID); e != "ASIGNADO" {
		t.Errorf("tras liberación fallida el viaje quedó %s, quiere ASIGNADO", e)
	}
	if vigentes() != 1 || contar(t, ctx, `SELECT count(*) FROM asignacion.historia_asignacion WHERE accion='liberar'`) != 0 {
		t.Error("la liberación fallida dejó rastro")
	}

	if err := svc.ConLiberacion(ctx, viajeID, "m", func(context.Context, pgx.Tx) error { return errors.New("fn falla") }); err == nil {
		t.Fatal("fn fallida debía propagarse")
	}
	if vigentes() != 1 {
		t.Error("fn fallida liberó la asignación")
	}

	if err := svc.ConLiberacion(ctx, viajeID, "m", cancela); err != nil {
		t.Fatalf("ConLiberacion: %v", err)
	}
	if e := estadoDe(t, ctx, viajeID); e != "CANCELADO_POR_CLIENTE" || vigentes() != 0 {
		t.Errorf("tras éxito: estado %s, vigentes %d", e, vigentes())
	}
}
