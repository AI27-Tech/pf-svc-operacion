package operacion_test

import (
	"context"
	"testing"
	"time"

	eventosv1 "github.com/AI27-Tech/pf-pkg-contracts/packages/api-client-go/eventos/ai27/eventos/v1"
	operclient "github.com/AI27-Tech/pf-pkg-contracts/packages/api-client-go/operacion"
	"github.com/AI27-Tech/pf-pkg-platform-go/auth"
	"github.com/AI27-Tech/pf-pkg-platform-go/bus"
	"github.com/AI27-Tech/pf-svc-operacion"
	"github.com/google/uuid"
	"google.golang.org/protobuf/encoding/protojson"
)

// unidadCambiada devuelve los unidad.cambiada de una unidad que el bus recibió.
func (b *busGrabador) unidadCambiada(unidad string) (out []*eventosv1.UnidadCambiada) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, s := range b.sobres {
		if s.Tipo != "unidad.cambiada" || s.AgregadoID != unidad {
			continue
		}
		ev := &eventosv1.UnidadCambiada{}
		if err := protojson.Unmarshal(s.Payload, ev); err == nil && s.Sensibilidad == bus.SensibilidadAmplia {
			out = append(out, ev)
		}
	}
	return out
}

// TestRelayDeRosterEntregaUnidadCambiadaYRepublica: crear una unidad por la
// fachada deja unidad.cambiada en roster.outbox, el worker outbox-relay:roster la
// entrega al bus (pool op_roster con search_path=roster) y el worker de
// republicación la vuelve a emitir con el mismo cambiada_en al arrancar.
func TestRelayDeRosterEntregaUnidadCambiadaYRepublica(t *testing.T) {
	ctx, cancelar := context.WithCancel(context.Background())
	defer cancelar()
	grabador := &busGrabador{}
	m := moduloCompletoCon(t, ctx, operacion.Deps{Verificador: autenticadorJefe{}, Atomos: catalogo, BusPublisher: grabador})
	u, err := m.Consultas().CrearUnidad(auth.ContextWithClaims(ctx, claimsJefe),
		operclient.UnidadEntrada{VehiculoId: coche(), CustodiosIds: []uuid.UUID{custodio()}})
	if err != nil {
		t.Fatalf("crear unidad: %v", err)
	}

	nombres := map[string]bool{}
	for _, w := range m.Workers() {
		nombres[w.Name()] = true
		if w.Name() == "outbox-relay:roster" || w.Name() == "republicacion:unidad.cambiada" {
			go func() { _ = w.Run(ctx) }()
		}
	}
	if !nombres["outbox-relay:roster"] || !nombres["republicacion:unidad.cambiada"] {
		t.Fatalf("Workers() sin los de roster: %v", nombres)
	}
	for fin := time.Now().Add(10 * time.Second); time.Now().Before(fin); time.Sleep(50 * time.Millisecond) {
		if evs := grabador.unidadCambiada(u.Id.String()); len(evs) == 2 {
			if !evs[0].CambiadaEn.AsTime().Equal(evs[1].CambiadaEn.AsTime()) || evs[0].VehiculoId != u.VehiculoId.String() || !evs[0].Activa {
				t.Fatalf("la republicación no repite el estado y el cambiada_en originales: %v", evs)
			}
			return
		}
	}
	t.Fatalf("el bus no recibió creación + republicación de unidad.cambiada (recibidos %d)", len(grabador.unidadCambiada(u.Id.String())))
}
