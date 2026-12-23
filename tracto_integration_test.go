package operacion_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	operclient "github.com/AI27-Tech/pf-pkg-contracts/packages/api-client-go/operacion"
	"github.com/AI27-Tech/pf-pkg-platform-go/auth"
	"github.com/AI27-Tech/pf-svc-operacion"
	"github.com/AI27-Tech/pf-svc-operacion/internal/dbtest"
	"github.com/google/uuid"
)

// tractoDeViaje lee el tracto que devuelven listarViajes y obtenerViaje y exige
// que coincidan (DEC-167 #6, DEC-187 #3).
func tractoDeViaje(t *testing.T, api operacion.ConsultasAPI, ctx context.Context, id operclient.Id) *operclient.Tracto {
	t.Helper()
	var enLista *operclient.Tracto
	encontrado := false
	for params := (operclient.ListarViajesParams{}); !encontrado; {
		pag, err := api.ListarViajes(ctx, params)
		if err != nil {
			t.Fatalf("listar: %v", err)
		}
		for _, v := range pag.Items {
			if v.Id == id {
				enLista, encontrado = v.Tracto, true
			}
		}
		if pag.CursorSiguiente == nil {
			break
		}
		params.Cursor = pag.CursorSiguiente
	}
	if !encontrado {
		t.Fatalf("listar no devolvió el viaje %s", id)
	}
	det, err := api.ObtenerViaje(ctx, id)
	if err != nil {
		t.Fatalf("obtener: %v", err)
	}
	if (enLista == nil) != (det.Viaje.Tracto == nil) || (enLista != nil && !tractoIgual(*enLista, *det.Viaje.Tracto)) {
		t.Errorf("listar y obtener difieren: %+v vs %+v", enLista, det.Viaje.Tracto)
	}
	return enLista
}

// TestTractoVigenteEnViaje: el viaje lleva el tracto del cliente (copiado al
// aprobar la solicitud) y, si la ficha lo edita, el de la ficha; sin dato, nil;
// un viaje creado por Operación con tracto lo guarda (texto vacío ⇒ NULL).
func TestTractoVigenteEnViaje(t *testing.T) {
	ctx := context.Background()
	m := moduloCompletoCon(t, ctx, operacion.Deps{Verificador: autenticadorRoles{tenant: uuid.NewString()}, Atomos: catalogo})
	mux := http.NewServeMux()
	m.Routes(mux)
	api := m.Consultas()
	jefe := auth.ContextWithClaims(ctx, claimsJefe)
	mon := auth.ContextWithClaims(ctx, claimsMonitorista)
	s := func(v string) *string { return &v }
	v := func(p *string) string { // sin panic si el campo es nil
		if p == nil {
			return "<nil>"
		}
		return *p
	}

	// Solicitud con tracto → aprobar → listar/obtener lo devuelven.
	idSol := sembrarPagada(t, ctx)
	admin, cerrar := dbtest.AdminConn(t, ctx)
	dbtest.Exec(t, ctx, admin, `UPDATE solicitudes.solicitud SET tracto='{"placas":"ABC-123","marca":"Kenworth"}' WHERE id='`+idSol.String()+`'`)
	cerrar()
	rec := llamar(t, mux, http.MethodPost, "/api/v1/solicitudes/"+idSol.String()+"/aprobacion", "jefe_operativo", ``)
	if rec.Code != http.StatusOK {
		t.Fatalf("aprobar: %d %s", rec.Code, rec.Body)
	}
	got := tractoDeViaje(t, api, jefe, idSol)
	if got == nil || v(got.Placas) != "ABC-123" || v(got.Marca) != "Kenworth" || got.Economico != nil {
		t.Fatalf("tracto copiado al aprobar: %+v", got)
	}

	// La ficha lo sobrescribe: listar devuelve el de la ficha.
	darAlcance(t, ctx, claimsMonitorista, idSol)
	if _, err := api.GuardarFicha(mon, idSol, operclient.FichaTecnicaEntrada{Tracto: &operclient.Tracto{Placas: s("ZZZ-999"), Economico: s("T-1")}}); err != nil {
		t.Fatalf("guardar ficha: %v", err)
	}
	got = tractoDeViaje(t, api, jefe, idSol)
	if got == nil || v(got.Placas) != "ZZZ-999" || v(got.Economico) != "T-1" || got.Marca != nil {
		t.Errorf("tracto tras la ficha: %+v", got)
	}

	// La ficha lo borra (`tracto: null` llega como &Tracto{}) → nil.
	if _, err := api.GuardarFicha(mon, idSol, operclient.FichaTecnicaEntrada{Tracto: &operclient.Tracto{}}); err != nil {
		t.Fatalf("borrar tracto en la ficha: %v", err)
	}
	if got := tractoDeViaje(t, api, jefe, idSol); got != nil {
		t.Errorf("tracto tras borrarlo en la ficha: %+v", got)
	}

	// Solicitud con tracto en blanco → nil, nunca un objeto vacío (llegaría al cliente).
	idBlanco := sembrarPagada(t, ctx)
	admin, cerrar = dbtest.AdminConn(t, ctx)
	dbtest.Exec(t, ctx, admin, `UPDATE solicitudes.solicitud SET tracto='{"placas":"","marca":"  "}' WHERE id='`+idBlanco.String()+`'`)
	cerrar()
	if rec := llamar(t, mux, http.MethodPost, "/api/v1/solicitudes/"+idBlanco.String()+"/aprobacion", "jefe_operativo", ``); rec.Code != http.StatusOK {
		t.Fatalf("aprobar en blanco: %d %s", rec.Code, rec.Body)
	}
	if got := tractoDeViaje(t, api, jefe, idBlanco); got != nil {
		t.Errorf("tracto en blanco de la solicitud: %+v", got)
	}

	// Sin tracto → nil. Con tracto al crear → se guarda, vacíos como NULL, y Crear lo devuelve.
	sin := viajeAprobado(t, ctx, api)
	if got := tractoDeViaje(t, api, jefe, sin); got != nil {
		t.Errorf("viaje sin tracto: %+v", got)
	}
	cli := uuid.New()
	fecha := time.Now().Add(24 * time.Hour).UTC()
	vj, err := api.CrearViaje(jefe, operclient.CrearViajeEntrada{
		ClienteId: &cli, Origen: "O", Destinos: []operclient.Destino{{Nombre: "D"}}, FechaHoraServicio: &fecha,
		Tracto: &operclient.Tracto{Placas: s("OPE-001"), Color: s("  ")},
	})
	if err != nil {
		t.Fatalf("crear con tracto: %v", err)
	}
	if vj.Tracto == nil || v(vj.Tracto.Placas) != "OPE-001" || vj.Tracto.Color != nil {
		t.Errorf("Crear devolvió %+v", vj.Tracto)
	}
	if got := tractoDeViaje(t, api, jefe, vj.Id); got == nil || v(got.Placas) != "OPE-001" || got.Color != nil {
		t.Errorf("tracto del viaje creado: %+v", got)
	}
}

// tractoIgual compara por valor: los campos son punteros a texto.
func tractoIgual(a, b operclient.Tracto) bool {
	v := func(p *string) string {
		if p == nil {
			return "\x00"
		}
		return *p
	}
	return v(a.Placas) == v(b.Placas) && v(a.Economico) == v(b.Economico) && v(a.Marca) == v(b.Marca) && v(a.Modelo) == v(b.Modelo) && v(a.Color) == v(b.Color)
}
