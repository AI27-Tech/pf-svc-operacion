package roster_test

import (
	"context"
	"sync"
	"testing"
	"time"

	operclient "github.com/AI27-Tech/pf-pkg-contracts/packages/api-client-go/operacion"
	"github.com/AI27-Tech/pf-svc-operacion/internal/roster"
	"github.com/google/uuid"
)

// Modificar contra Modificar y contra Republicar sobre la misma unidad, con el
// reloj fijo (el peor caso: todos empatan en el mismo µs). El bloqueo de la fila
// debe darle a cada cambio un cambiada_en distinto, sin perder ninguno.
func TestModificarConcurrenteCambiadaEnEstrictamenteCreciente(t *testing.T) {
	ctx := context.Background()
	s, _, db := entorno(t, ctx)
	u, err := s.Crear(ctx, entrada(uuid.New(), uuid.New()))
	if err != nil {
		t.Fatal(err)
	}

	const modificaciones, republicaciones = 12, 4
	vehiculos := make([]uuid.UUID, modificaciones)
	var wg sync.WaitGroup
	errs := make(chan error, modificaciones+republicaciones)
	start := make(chan struct{})
	for i := range vehiculos {
		vehiculos[i] = uuid.New()
		wg.Add(1)
		go func(v uuid.UUID) {
			defer wg.Done()
			<-start
			_, err := s.Modificar(ctx, u.Id, operclient.UnidadModificacion{VehiculoId: &v})
			errs <- err
		}(vehiculos[i])
	}
	for range republicaciones {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := s.Republicar(ctx)
			errs <- err
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("operación concurrente: %v", err)
		}
	}

	// Cada instante nombra un solo estado (la republicación repite un par ya
	// escrito; nunca un instante con otro vehículo).
	estadoPorInstante := map[time.Time]string{}
	for _, ev := range eventos(t, ctx, db, u.Id) {
		ts, v := ev.CambiadaEn.AsTime(), ev.VehiculoId
		if previo, ok := estadoPorInstante[ts]; ok && previo != v {
			t.Fatalf("cambiada_en %v compartido por dos estados: %s y %s", ts, previo, v)
		}
		estadoPorInstante[ts] = v
	}
	// Sin pérdidas: el alta y cada Modificar dejaron un estado propio, con un
	// instante distinto (1 + modificaciones), y todos los vehículos aparecen.
	if len(estadoPorInstante) != 1+modificaciones {
		t.Errorf("estados distintos = %d, quiero %d", len(estadoPorInstante), 1+modificaciones)
	}
	vistos := map[string]bool{}
	for _, v := range estadoPorInstante {
		vistos[v] = true
	}
	for _, v := range vehiculos {
		if !vistos[v.String()] {
			t.Errorf("se perdió el cambio a %s", v)
		}
	}
	// La fila queda con el mayor instante y el vehículo que lo publicó.
	var maxTs time.Time
	for ts := range estadoPorInstante {
		if ts.After(maxTs) {
			maxTs = ts
		}
	}
	var vehiculo string
	if err := db.QueryRow(ctx, `SELECT vehiculo_id FROM roster.unidad WHERE id = $1`, u.Id).Scan(&vehiculo); err != nil {
		t.Fatal(err)
	}
	if c := cambiadaEn(t, ctx, db, u.Id); c == nil || !c.Equal(maxTs) || estadoPorInstante[maxTs] != vehiculo {
		t.Errorf("la fila (%v, %s) no coincide con el último evento (%v, %s)", c, vehiculo, maxTs, estadoPorInstante[maxTs])
	}
}

// Ready falla antes del primer intento, sigue fallando si Republicar falla y
// pasa al lograrla; el reintento solo repite las unidades que fallaron.
func TestWorkerReadyYReintentoSoloDeLasFallidas(t *testing.T) {
	ctx := context.Background()
	s, _, db := entorno(t, ctx)
	buena, _ := s.Crear(ctx, entrada(uuid.New(), uuid.New()))
	mala, _ := s.Crear(ctx, entrada(uuid.New(), uuid.New()))

	w := roster.NuevoWorkerRepublicacion(s, 50*time.Millisecond)
	if err := w.Ready(ctx); err == nil {
		t.Fatal("Ready debe fallar antes del primer intento")
	}

	// Un disparador hace fallar solo la unidad `mala` al escribir su evento.
	for _, q := range []string{
		`CREATE FUNCTION roster.falla() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'falla inyectada'; END $$`,
		`CREATE TRIGGER falla BEFORE INSERT ON roster.outbox FOR EACH ROW WHEN (NEW.agregado_id = '` + mala.Id.String() + `') EXECUTE FUNCTION roster.falla()`,
	} {
		if _, err := db.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		_, _ = db.Exec(ctx, `DROP TRIGGER IF EXISTS falla ON roster.outbox`)
		_, _ = db.Exec(ctx, `DROP FUNCTION IF EXISTS roster.falla()`)
	})

	cctx, cancel := context.WithCancel(ctx)
	hecho := make(chan error, 1)
	go func() { hecho <- w.Run(cctx) }()
	defer func() { cancel(); <-hecho }()

	// La buena sale en el primer intento; mientras la mala falle, Ready sigue rojo.
	espera := func(cond func() bool, msg string) {
		t.Helper()
		for fin := time.Now().Add(10 * time.Second); !cond(); time.Sleep(10 * time.Millisecond) {
			if time.Now().After(fin) {
				t.Fatal(msg)
			}
		}
	}
	espera(func() bool { return len(eventos(t, ctx, db, buena.Id)) == 2 }, "no republicó la unidad buena")
	time.Sleep(300 * time.Millisecond) // varios reintentos fallidos
	if err := w.Ready(ctx); err == nil {
		t.Fatal("Ready debe seguir fallando mientras Republicar falla")
	}

	if _, err := db.Exec(ctx, `DROP TRIGGER falla ON roster.outbox`); err != nil {
		t.Fatal(err)
	}
	espera(func() bool { return w.Ready(ctx) == nil }, "Ready no pasó tras lograr la republicación")
	if n := len(eventos(t, ctx, db, mala.Id)); n != 2 {
		t.Errorf("eventos de la unidad fallida = %d, quiero 2 (alta + una republicación)", n)
	}
	if n := len(eventos(t, ctx, db, buena.Id)); n != 2 {
		t.Errorf("la unidad buena se republicó otra vez en el reintento: eventos = %d, quiero 2", n)
	}
}
