package viajes_test

import (
	"context"
	"testing"
	"time"

	operclient "github.com/AI27-Tech/pf-pkg-contracts/packages/api-client-go/operacion"
	"github.com/AI27-Tech/pf-svc-operacion/internal/dbtest"
	"github.com/AI27-Tech/pf-svc-operacion/internal/viajes"
)

var t0 = time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)

// filasSinSenal devuelve (abierta_en, cerrada_en) de cada SIN_SENAL del viaje, en orden.
func filasSinSenal(t *testing.T, ctx context.Context, id operclient.Id) (out [][2]*time.Time) {
	t.Helper()
	admin, cerrar := dbtest.AdminConn(t, ctx)
	defer cerrar()
	rows, err := admin.Query(ctx,
		`SELECT abierta_en, cerrada_en FROM viajes.condicion_viaje WHERE viaje_id=$1 AND tipo='SIN_SENAL' ORDER BY abierta_en`, id)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var a, c *time.Time
		if err := rows.Scan(&a, &c); err != nil {
			t.Fatal(err)
		}
		out = append(out, [2]*time.Time{a, c})
	}
	return out
}

func viajeEnCurso(t *testing.T, ctx context.Context, svc *viajes.Servicio) operclient.Id {
	t.Helper()
	v := crearInterno(t, ctx, svc)
	forzarEstado(t, ctx, v.Id, "EN_TRANSITO")
	return v.Id
}

func aplica(t *testing.T, motivo string, err error, quiero string) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	if motivo != quiero {
		t.Fatalf("motivo = %q, want %q", motivo, quiero)
	}
}

// Ciclo normal más reentregas: el detectado repetido (abierta) y el recuperado
// repetido (ya cerrada) se descartan; un detectado reentregado tras su recuperado
// se descarta por cerrada_en (reglas 1, 2 y 4).
func TestSinSenalReentrega(t *testing.T) {
	ctx := context.Background()
	svc := prepara(t, ctx)
	id := viajeEnCurso(t, ctx, svc)

	m, err := svc.AbrirSinSenal(ctx, id, t0)
	aplica(t, m, err, "")
	m, err = svc.AbrirSinSenal(ctx, id, t0)
	aplica(t, m, err, viajes.DescarteYaAbierta)

	det, _ := svc.Obtener(ctx, id)
	if len(det.CondicionesActivas) != 1 || det.CondicionesActivas[0].Tipo != operclient.SINSENAL {
		t.Fatalf("condiciones activas = %+v, want una SIN_SENAL", det.CondicionesActivas)
	}
	if estadoDe(t, ctx, id) != "EN_TRANSITO" {
		t.Error("SIN_SENAL no debe cambiar el estado del viaje")
	}

	m, err = svc.CerrarSinSenal(ctx, id, t0.Add(time.Minute))
	aplica(t, m, err, "")
	m, err = svc.CerrarSinSenal(ctx, id, t0.Add(time.Minute))
	aplica(t, m, err, viajes.DescarteSinAbierta)
	m, err = svc.AbrirSinSenal(ctx, id, t0) // regla 4
	aplica(t, m, err, viajes.DescarteInstanteViejo)
	m, err = svc.AbrirSinSenal(ctx, id, t0.Add(time.Minute)) // igual al cerrada_en: no es posterior
	aplica(t, m, err, viajes.DescarteInstanteViejo)

	// Un ciclo nuevo posterior sí abre, y deja la historia de ambos.
	m, err = svc.AbrirSinSenal(ctx, id, t0.Add(2*time.Minute))
	aplica(t, m, err, "")
	if n := len(filasSinSenal(t, ctx, id)); n != 2 {
		t.Errorf("filas SIN_SENAL = %d, want 2", n)
	}
	if n := contarEventos(t, ctx, "viaje.condicion_abierta", id.String()); n != 2 {
		t.Errorf("condicion_abierta en outbox = %d, want 2", n)
	}
	if n := contarEventos(t, ctx, "viaje.condicion_cerrada", id.String()); n != 1 {
		t.Errorf("condicion_cerrada en outbox = %d, want 1", n)
	}
}

// Orden invertido: recuperado antes que detectado se descarta, y uno con
// recuperado_en < abierta_en (reentrega de un ciclo anterior) no cierra el ciclo nuevo.
func TestSinSenalOrdenInvertido(t *testing.T) {
	ctx := context.Background()
	svc := prepara(t, ctx)
	id := viajeEnCurso(t, ctx, svc)

	m, err := svc.CerrarSinSenal(ctx, id, t0.Add(time.Minute)) // sin fila abierta
	aplica(t, m, err, viajes.DescarteSinAbierta)

	m, err = svc.AbrirSinSenal(ctx, id, t0.Add(10*time.Minute))
	aplica(t, m, err, "")
	m, err = svc.CerrarSinSenal(ctx, id, t0.Add(time.Minute)) // recuperado_en < abierta_en
	aplica(t, m, err, viajes.DescarteSinAbierta)
	if f := filasSinSenal(t, ctx, id); len(f) != 1 || f[0][1] != nil {
		t.Fatalf("la condición debía seguir abierta: %+v", f)
	}
	// recuperado_en == abierta_en sí cierra (cerrada_en = abierta_en).
	m, err = svc.CerrarSinSenal(ctx, id, t0.Add(10*time.Minute))
	aplica(t, m, err, "")
}

// El detectado solo aplica con el viaje en curso.
func TestSinSenalSoloEnCurso(t *testing.T) {
	ctx := context.Background()
	svc := prepara(t, ctx)
	v := crearInterno(t, ctx, svc)
	for _, e := range []string{"APROBADO", "ASIGNADO", "CERRADO"} {
		forzarEstado(t, ctx, v.Id, e)
		m, err := svc.AbrirSinSenal(ctx, v.Id, t0)
		aplica(t, m, err, viajes.DescarteViajeNoEnCurso)
	}
	m, err := svc.AbrirSinSenal(ctx, [16]byte{1}, t0)
	aplica(t, m, err, viajes.DescarteViajeInexistente)
	if n := len(filasSinSenal(t, ctx, v.Id)); n != 0 {
		t.Errorf("no debía abrir nada, hay %d filas", n)
	}
}

// Regla 5: cerrar el viaje cierra la condición en la misma tx, con
// cerrada_en = max(instante de la transición, abierta_en).
func TestSinSenalSeCierraAlTerminarElViaje(t *testing.T) {
	ctx := context.Background()
	svc := prepara(t, ctx)

	// Caso normal: abierta_en en el pasado, cerrada_en = instante del cierre (ahora).
	id := viajeEnCurso(t, ctx, svc)
	forzarEstado(t, ctx, id, "EN_DESTINO")
	m, err := svc.AbrirSinSenal(ctx, id, t0)
	aplica(t, m, err, "")
	antes := time.Now().Add(-time.Second)
	if _, err := transicionarInterno(svc, ctx, id,
		operclient.TransicionEntrada{AEstado: operclient.CERRADO, MotivoCierre: ptrMotivo(operclient.Normal)}, "jefe_operativo"); err != nil {
		t.Fatal(err)
	}
	f := filasSinSenal(t, ctx, id)
	if len(f) != 1 || f[0][1] == nil || f[0][1].Before(antes) {
		t.Fatalf("la condición debía cerrarse al terminar: %+v", f)
	}
	if n := contarEventos(t, ctx, "viaje.condicion_cerrada", id.String()); n != 1 {
		t.Errorf("condicion_cerrada = %d, want 1", n)
	}
	// Un recuperado posterior es no-op (viaje terminal) y un detectado se descarta.
	m, err = svc.CerrarSinSenal(ctx, id, time.Now())
	aplica(t, m, err, viajes.DescarteSinAbierta)
	m, err = svc.AbrirSinSenal(ctx, id, time.Now().Add(time.Hour))
	aplica(t, m, err, viajes.DescarteViajeNoEnCurso)

	// abierta_en en el futuro respecto del reloj: cerrada_en = abierta_en, nunca antes.
	id2 := viajeEnCurso(t, ctx, svc)
	forzarEstado(t, ctx, id2, "EN_DESTINO")
	futuro := time.Now().Add(time.Hour).Truncate(time.Microsecond)
	m, err = svc.AbrirSinSenal(ctx, id2, futuro)
	aplica(t, m, err, "")
	if _, err := transicionarInterno(svc, ctx, id2,
		operclient.TransicionEntrada{AEstado: operclient.CERRADO, MotivoCierre: ptrMotivo(operclient.Normal)}, "jefe_operativo"); err != nil {
		t.Fatal(err)
	}
	f = filasSinSenal(t, ctx, id2)
	if f[0][1] == nil || !f[0][1].Equal(futuro) {
		t.Errorf("cerrada_en = %v, want %v (max con abierta_en)", f[0][1], futuro)
	}
}
