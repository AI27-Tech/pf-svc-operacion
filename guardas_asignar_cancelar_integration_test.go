package operacion_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	operclient "github.com/AI27-Tech/pf-pkg-contracts/packages/api-client-go/operacion"
	"github.com/AI27-Tech/pf-pkg-platform-go/auth"
	platformerrors "github.com/AI27-Tech/pf-pkg-platform-go/errors"
	"github.com/AI27-Tech/pf-svc-operacion"
	"github.com/AI27-Tech/pf-svc-operacion/internal/dbtest"
)

// verificadorPorRol devuelve claims con el rol igual al token ("cliente" va con
// audiencia Cliente). Las tablas de abajo escriben cada celda a mano: no leen
// `facultades` para decidir qué se espera.
type verificadorPorRol struct{}

func (verificadorPorRol) VerifyToken(_ context.Context, token string) (*auth.Claims, error) {
	return claimsDeRol(token), nil
}

func claimsDeRol(rol string) *auth.Claims {
	aud := auth.AudienciaInterno
	if rol == "cliente" {
		aud = auth.AudienciaCliente
	}
	return &auth.Claims{Subject: "sub-" + rol, Rol: rol, Audiencia: aud}
}

func estadoDe(t *testing.T, ctx context.Context, id operclient.Id) string {
	t.Helper()
	admin, cerrar := dbtest.AdminConn(t, ctx)
	defer cerrar()
	var e string
	if err := admin.QueryRow(ctx, "SELECT estado FROM viajes.viaje WHERE id=$1", id).Scan(&e); err != nil {
		t.Fatalf("leer estado: %v", err)
	}
	return e
}

// TestAsignarRecursosPorRol: DEC-060 #1. Solo jefe_operativo y administrador
// asignan; el resto de los internos (con alcance sobre el viaje) recibe 403 y el
// viaje no se mueve; un monitorista sin alcance recibe 404 (el alcance va antes).
func TestAsignarRecursosPorRol(t *testing.T) {
	ctx := context.Background()
	m := moduloCompletoCon(t, ctx, operacionDeps())
	api := m.Consultas()

	for _, tc := range []struct {
		rol  string
		want int
	}{
		{"jefe_operativo", 200}, {"administrador", 200},
		{"monitorista", 403}, {"supervisor", 403}, {"coordinador", 403},
		{"ejecutivo", 403}, {"reaccion", 403}, {"cotizacion", 403}, {"cliente", 403},
	} {
		for _, transporte := range []string{"fachada", "HTTP"} {
			t.Run(tc.rol+"/"+transporte, func(t *testing.T) {
				id := viajeAprobado(t, ctx, api)
				claims := claimsDeRol(tc.rol)
				darAlcance(t, ctx, claims, id)
				u := crear(t, api, moto(), custodio()).Id
				var status int
				if transporte == "fachada" {
					_, err := api.AsignarRecursos(auth.ContextWithClaims(ctx, claims), id, operclient.AsignacionEntrada{UnidadesIds: []operclient.Id{u}})
					status = 200
					if err != nil {
						status = platformerrors.AsCategory(err).HTTPStatus()
					}
				} else {
					status = pedir(m, http.MethodPost, "/api/v1/viajes/"+id.String()+"/asignacion", `{"unidades_ids":["`+u.String()+`"]}`, tc.rol).Code
				}
				if status != tc.want {
					t.Fatalf("%s %s: status %d, quiere %d", tc.rol, transporte, status, tc.want)
				}
				if want := map[bool]string{true: "ASIGNADO", false: "APROBADO"}[tc.want == 200]; estadoDe(t, ctx, id) != want {
					t.Errorf("estado tras %d: %s, quiere %s", status, estadoDe(t, ctx, id), want)
				}
			})
		}
	}

	t.Run("monitorista fuera de alcance: 404 antes que 403", func(t *testing.T) {
		id := viajeAprobado(t, ctx, api) // sin darAlcance
		u := crear(t, api, moto(), custodio()).Id
		_, err := api.AsignarRecursos(como(claimsDeRol("monitorista")), id, operclient.AsignacionEntrada{UnidadesIds: []operclient.Id{u}})
		if got := platformerrors.AsCategory(err).HTTPStatus(); got != 404 {
			t.Errorf("fachada: %d (%v), quiere 404", got, err)
		}
		if rec := pedir(m, http.MethodPost, "/api/v1/viajes/"+id.String()+"/asignacion", `{"unidades_ids":["`+u.String()+`"]}`, "monitorista"); rec.Code != 404 {
			t.Errorf("HTTP: %d %s, quiere 404", rec.Code, rec.Body)
		}
	})
}

// TestCancelarEnNombreDelClienteOperacion: DEC-156 #1 a #3. jefe_operativo y
// administrador cancelan desde APROBADO, ASIGNADO y APTO_PARA_SALIDA con motivo;
// sin motivo 400; los demás roles 403 y el viaje no se mueve. La penalización sale
// del origen del viaje, y la historia guarda al actor interno.
func TestCancelarEnNombreDelClienteOperacion(t *testing.T) {
	ctx := context.Background()
	m := moduloCompletoCon(t, ctx, operacionDeps())
	api := m.Consultas()
	admin, cerrar := dbtest.AdminConn(t, ctx)
	defer cerrar()

	const motivo = "el cliente canceló por teléfono"
	cuerpo := func(causa string) (operclient.TransicionEntrada, string) {
		if causa == "" {
			return operclient.TransicionEntrada{AEstado: operclient.CANCELADOPORCLIENTE}, `{"a_estado":"CANCELADO_POR_CLIENTE"}`
		}
		return operclient.TransicionEntrada{AEstado: operclient.CANCELADOPORCLIENTE, Causa: &causa},
			`{"a_estado":"CANCELADO_POR_CLIENTE","causa":"` + causa + `"}`
	}
	// intenta cancela con el rol y el transporte dados y devuelve status y viaje.
	intenta := func(t *testing.T, id operclient.Id, rol, transporte, causa string) (int, *operclient.Viaje) {
		in, body := cuerpo(causa)
		if transporte == "fachada" {
			v, err := api.TransicionarViaje(como(claimsDeRol(rol)), id, in)
			if err != nil {
				return platformerrors.AsCategory(err).HTTPStatus(), nil
			}
			return 200, v
		}
		rec := pedir(m, http.MethodPost, "/api/v1/viajes/"+id.String()+"/transiciones", body, rol)
		var v operclient.Viaje
		if rec.Code == 200 {
			if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
				t.Fatalf("respuesta HTTP: %v", err)
			}
		}
		return rec.Code, &v
	}
	enEstado := func(t *testing.T, estado string) operclient.Id {
		id := viajeAprobado(t, ctx, api)
		if _, err := admin.Exec(ctx, "UPDATE viajes.viaje SET estado=$1 WHERE id=$2", estado, id); err != nil {
			t.Fatalf("preparar estado: %v", err)
		}
		return id
	}

	roles := []struct {
		rol  string
		want int // con motivo
	}{
		{"jefe_operativo", 200}, {"administrador", 200},
		{"monitorista", 403}, {"supervisor", 403}, {"coordinador", 403},
		{"ejecutivo", 403}, {"reaccion", 403}, {"cotizacion", 403},
	}
	for _, tc := range roles {
		for _, transporte := range []string{"fachada", "HTTP"} {
			for _, de := range []string{"APROBADO", "ASIGNADO", "APTO_PARA_SALIDA"} {
				t.Run(tc.rol+"/"+transporte+"/"+de, func(t *testing.T) {
					id := enEstado(t, de)
					darAlcance(t, ctx, claimsDeRol(tc.rol), id)
					status, v := intenta(t, id, tc.rol, transporte, motivo)
					if status != tc.want {
						t.Fatalf("con motivo: status %d, quiere %d", status, tc.want)
					}
					want := de
					if tc.want == 200 {
						want = "CANCELADO_POR_CLIENTE"
						if v.Estado != operclient.CANCELADOPORCLIENTE {
							t.Errorf("respuesta: estado %q", v.Estado)
						}
					}
					if got := estadoDe(t, ctx, id); got != want {
						t.Errorf("estado en BD %s, quiere %s", got, want)
					}
				})
			}
		}
	}

	// Motivo obligatorio: ausente o en blanco, 400, el viaje no se mueve. Un rol
	// sin facultad recibe 403 aunque falte el motivo (la facultad va primero).
	for _, tc := range []struct {
		rol, causa string
		want       int
	}{
		{"jefe_operativo", "", 400}, {"administrador", "", 400},
		{"jefe_operativo", "   ", 400}, {"administrador", "   ", 400},
		{"monitorista", "", 403}, {"supervisor", "", 403}, {"coordinador", "", 403},
	} {
		for _, transporte := range []string{"fachada", "HTTP"} {
			t.Run("sin motivo/"+tc.rol+"/"+transporte, func(t *testing.T) {
				id := enEstado(t, "APROBADO")
				darAlcance(t, ctx, claimsDeRol(tc.rol), id)
				if status, _ := intenta(t, id, tc.rol, transporte, tc.causa); status != tc.want {
					t.Fatalf("status %d, quiere %d", status, tc.want)
				}
				if got := estadoDe(t, ctx, id); got != "APROBADO" {
					t.Errorf("estado en BD %s, quiere APROBADO", got)
				}
			})
		}
	}

	// Monitorista fuera de alcance: 404, no 403 (el alcance va antes).
	t.Run("monitorista fuera de alcance", func(t *testing.T) {
		id := enEstado(t, "APROBADO")
		if status, _ := intenta(t, id, "monitorista", "fachada", motivo); status != 404 {
			t.Errorf("status %d, quiere 404", status)
		}
	})

	// Un estado que no es arista de cancelación sigue en 409 aunque el rol pueda.
	t.Run("EN_TRANSITO no se cancela", func(t *testing.T) {
		id := enEstado(t, "EN_TRANSITO")
		if status, _ := intenta(t, id, "jefe_operativo", "fachada", motivo); status != 409 {
			t.Errorf("status %d, quiere 409", status)
		}
	})

	// Penalización por origen (DEC-156 #3, DEC-148 #14 y #27): no se recalcula.
	for _, tc := range []struct {
		nombre string
		nacio  bool
	}{{"nacido de solicitud: con marca", true}, {"creado por Operación: sin marca", false}} {
		t.Run(tc.nombre, func(t *testing.T) {
			id := enEstado(t, "ASIGNADO")
			if _, err := admin.Exec(ctx, "UPDATE viajes.viaje SET nacio_de_solicitud=$1 WHERE id=$2", tc.nacio, id); err != nil {
				t.Fatalf("preparar origen: %v", err)
			}
			status, v := intenta(t, id, "jefe_operativo", "fachada", motivo)
			if status != 200 || v.CancelacionConPenalizacion == nil || *v.CancelacionConPenalizacion != tc.nacio {
				t.Fatalf("status %d, cancelacion_con_penalizacion %v, quiere 200 y %v", status, v.CancelacionConPenalizacion, tc.nacio)
			}
		})
	}

	// Auditoría: la historia nombra al interno y guarda el motivo, no al cliente.
	t.Run("actor real en la historia", func(t *testing.T) {
		id := enEstado(t, "APROBADO")
		if status, _ := intenta(t, id, "administrador", "fachada", motivo); status != 200 {
			t.Fatalf("status %d", status)
		}
		var actor, causa string
		if err := admin.QueryRow(ctx, `SELECT actor_id, causa FROM viajes.transicion_viaje WHERE viaje_id=$1 AND a_estado='CANCELADO_POR_CLIENTE'`, id).Scan(&actor, &causa); err != nil {
			t.Fatalf("leer historia: %v", err)
		}
		if actor != "sub-administrador" || causa != motivo {
			t.Errorf("historia: actor %q causa %q, quiere sub-administrador y %q", actor, causa, motivo)
		}
	})
}

func operacionDeps() operacion.Deps {
	return operacion.Deps{Verificador: verificadorPorRol{}, Atomos: catalogo}
}
