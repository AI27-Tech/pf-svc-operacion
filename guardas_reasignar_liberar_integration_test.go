package operacion_test

import (
	"context"
	"net/http"
	"testing"

	operclient "github.com/AI27-Tech/pf-pkg-contracts/packages/api-client-go/operacion"
	"github.com/AI27-Tech/pf-pkg-platform-go/auth"
	platformerrors "github.com/AI27-Tech/pf-pkg-platform-go/errors"
	"github.com/AI27-Tech/pf-svc-operacion/internal/dbtest"
)

// TestReasignarRecursosPorRol: DEC-157 #1. Solo jefe_operativo y administrador
// reasignan; el resto de los internos con alcance recibe 403 y la escolta no
// cambia; un monitorista sin alcance recibe 404 (el alcance va antes).
func TestReasignarRecursosPorRol(t *testing.T) {
	ctx := context.Background()
	m := moduloCompletoCon(t, ctx, operacionDeps())
	api := m.Consultas()
	admin, cerrar := dbtest.AdminConn(t, ctx)
	defer cerrar()

	asignado := func(t *testing.T) (operclient.Id, operclient.Id) {
		id := viajeAprobado(t, ctx, api)
		u := crear(t, api, moto(), custodio()).Id
		if _, err := api.AsignarRecursos(como(claimsJefe), id, operclient.AsignacionEntrada{UnidadesIds: ids(u)}); err != nil {
			t.Fatalf("asignar: %v", err)
		}
		return id, u
	}
	reasignar := func(id, nueva operclient.Id, rol string) int {
		return pedir(m, http.MethodPatch, "/api/v1/viajes/"+id.String()+"/asignacion",
			`{"unidades_ids":["`+nueva.String()+`"],"motivo":"cambio de patrulla"}`, rol).Code
	}
	unidadVigente := func(id operclient.Id) (u string) {
		if err := admin.QueryRow(ctx, `SELECT r.unidad_id::text FROM asignacion.asignacion_viaje a
			JOIN asignacion.reserva_recurso r ON r.asignacion_id=a.id WHERE a.viaje_id=$1 AND a.liberada_en IS NULL`, id).Scan(&u); err != nil {
			t.Fatalf("unidad vigente: %v", err)
		}
		return u
	}

	for _, tc := range []struct {
		rol  string
		want int
	}{
		{"jefe_operativo", 200}, {"administrador", 200},
		{"monitorista", 403}, {"supervisor", 403}, {"coordinador", 403},
		{"ejecutivo", 403}, {"reaccion", 403}, {"cotizacion", 403},
	} {
		t.Run(tc.rol, func(t *testing.T) {
			id, vieja := asignado(t)
			darAlcance(t, ctx, claimsDeRol(tc.rol), id)
			nueva := crear(t, api, moto(), custodio()).Id
			if got := reasignar(id, nueva, tc.rol); got != tc.want {
				t.Fatalf("status %d, quiere %d", got, tc.want)
			}
			want := vieja.String()
			if tc.want == 200 {
				want = nueva.String()
			}
			if got := unidadVigente(id); got != want {
				t.Errorf("escolta vigente %s, quiere %s", got, want)
			}
		})
	}

	t.Run("monitorista fuera de alcance: 404 antes que 403", func(t *testing.T) {
		id, _ := asignado(t) // sin darAlcance
		nueva := crear(t, api, moto(), custodio()).Id
		if got := reasignar(id, nueva, "monitorista"); got != 404 {
			t.Errorf("status %d, quiere 404", got)
		}
	})
}

// TestCancelarLiberaLaReserva: DEC-157 #3. Cancelar un viaje ASIGNADO o
// APTO_PARA_SALIDA, el cliente o Operación, libera la reserva en la misma tx: otro
// viaje asigna la misma unidad en la misma ventana y la historia guarda 'liberar'
// con el motivo.
func TestCancelarLiberaLaReserva(t *testing.T) {
	ctx := context.Background()
	m := moduloCompletoCon(t, ctx, operacionDeps())
	api := m.Consultas()
	admin, cerrar := dbtest.AdminConn(t, ctx)
	defer cerrar()

	const motivo = "ya no se necesita la escolta"
	for _, de := range []string{"ASIGNADO", "APTO_PARA_SALIDA"} {
		for _, quien := range []string{"cliente", "operacion"} {
			t.Run(de+"/"+quien, func(t *testing.T) {
				id := viajeAprobado(t, ctx, api)
				u := crear(t, api, moto(), custodio()).Id
				if _, err := api.AsignarRecursos(como(claimsJefe), id, operclient.AsignacionEntrada{UnidadesIds: ids(u)}); err != nil {
					t.Fatalf("asignar: %v", err)
				}
				if de != "ASIGNADO" {
					dbtest.Exec(t, ctx, admin, "UPDATE viajes.viaje SET estado='"+de+"' WHERE id='"+id.String()+"'")
				}
				// Control: mientras el viaje vive, la unidad está bloqueada.
				otro := viajeAprobado(t, ctx, api)
				_, err := api.AsignarRecursos(como(claimsJefe), otro, operclient.AsignacionEntrada{UnidadesIds: ids(u)})
				if got := platformerrors.AsCategory(err).HTTPStatus(); got != 409 {
					t.Fatalf("antes de cancelar: status %d (%v), quiere 409", got, err)
				}

				claims := claimsDeRol("jefe_operativo")
				if quien == "cliente" {
					var cli string
					if err := admin.QueryRow(ctx, "SELECT cliente_id::text FROM viajes.viaje WHERE id=$1", id).Scan(&cli); err != nil {
						t.Fatal(err)
					}
					claims = &auth.Claims{Subject: "sub-cliente", Rol: "cliente", Audiencia: auth.AudienciaCliente, TenantID: cli}
				}
				c := motivo
				if _, err := api.TransicionarViaje(como(claims), id, operclient.TransicionEntrada{AEstado: operclient.CANCELADOPORCLIENTE, Causa: &c}); err != nil {
					t.Fatalf("cancelar: %v", err)
				}

				var n int
				if err := admin.QueryRow(ctx, `SELECT count(*) FROM asignacion.reserva_recurso r JOIN asignacion.asignacion_viaje a ON a.id=r.asignacion_id WHERE a.viaje_id=$1`, id).Scan(&n); err != nil || n != 0 {
					t.Errorf("reservas tras cancelar: %d (%v), quiere 0", n, err)
				}
				var accion, mot string
				if err := admin.QueryRow(ctx, `SELECT accion, motivo FROM asignacion.historia_asignacion WHERE viaje_id=$1 AND accion='liberar'`, id).Scan(&accion, &mot); err != nil || mot != motivo {
					t.Errorf("historia liberar: motivo %q (%v), quiere %q", mot, err, motivo)
				}
				if _, err := api.AsignarRecursos(como(claimsJefe), otro, operclient.AsignacionEntrada{UnidadesIds: ids(u)}); err != nil {
					t.Errorf("la unidad liberada no se pudo asignar a otro viaje: %v", err)
				}
				if got := estadoDe(t, ctx, id); got != "CANCELADO_POR_CLIENTE" {
					t.Errorf("estado %s", got)
				}
			})
		}
	}
}
