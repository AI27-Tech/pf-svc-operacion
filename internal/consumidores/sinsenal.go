// Consumidor durable de sin_senal.detectado y sin_senal.recuperado (E2-T14,
// DEC-166, tracer.55). tracking detecta por viaje y publica; operacion abre y
// cierra la condición SIN_SENAL en viajes.condicion_viaje. La idempotencia es
// durable y la dan las reglas del servicio (viajes.AbrirSinSenal /
// CerrarSinSenal) sobre la propia tabla, no un conjunto en memoria.
package consumidores

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	eventosv1 "github.com/AI27-Tech/pf-pkg-contracts/packages/api-client-go/eventos/ai27/eventos/v1"
	"github.com/AI27-Tech/pf-pkg-platform-go/bus"
	"github.com/AI27-Tech/pf-svc-operacion/internal/viajes"
	"github.com/google/uuid"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// Tipos que este consumidor procesa (registro.tipos.yaml, tracer.55).
const (
	TipoSinSenalDetectado  = "sin_senal.detectado"
	TipoSinSenalRecuperado = "sin_senal.recuperado"
)

// CondicionSinSenal es lo que el consumidor necesita del caso de uso de viajes.
// Cada método devuelve el motivo del descarte ("" si aplicó).
type CondicionSinSenal interface {
	AbrirSinSenal(ctx context.Context, viajeID uuid.UUID, detectadoEn time.Time) (string, error)
	CerrarSinSenal(ctx context.Context, viajeID uuid.UUID, recuperadoEn time.Time) (string, error)
}

// ConsumidorSinSenal abre y cierra la condición SIN_SENAL.
type ConsumidorSinSenal struct {
	cond CondicionSinSenal
	log  *slog.Logger
}

// NuevoConsumidorSinSenal construye el consumidor. log nil usa el de por defecto.
func NuevoConsumidorSinSenal(cond CondicionSinSenal, log *slog.Logger) *ConsumidorSinSenal {
	if log == nil {
		log = slog.Default()
	}
	return &ConsumidorSinSenal{cond: cond, log: log}
}

// Procesar maneja un sobre. Un evento inválido (payload ilegible, viaje_id que no
// es UUID, instante ausente o fuera de rango) o descartado por las reglas se
// acusa con log y sin escribir: reintentarlo daría lo mismo. Solo un error de
// base se devuelve para reintentar.
func (c *ConsumidorSinSenal) Procesar(ctx context.Context, s bus.Sobre) error {
	var (
		viajeRaw string
		instante *timestamppb.Timestamp
		aplicar  func(uuid.UUID, time.Time) (string, error)
	)
	switch s.Tipo {
	case TipoSinSenalDetectado:
		ev := &eventosv1.SinSenalDetectado{}
		if err := leerSinSenal(s.Payload, ev); err != nil {
			return c.invalido(s, err)
		}
		viajeRaw, instante = ev.GetViajeId(), ev.GetDetectadoEn()
		aplicar = func(id uuid.UUID, t time.Time) (string, error) { return c.cond.AbrirSinSenal(ctx, id, t) }
	case TipoSinSenalRecuperado:
		ev := &eventosv1.SinSenalRecuperado{}
		if err := leerSinSenal(s.Payload, ev); err != nil {
			return c.invalido(s, err)
		}
		viajeRaw, instante = ev.GetViajeId(), ev.GetRecuperadoEn()
		aplicar = func(id uuid.UUID, t time.Time) (string, error) { return c.cond.CerrarSinSenal(ctx, id, t) }
	default:
		return nil // no es lo nuestro; acuse sin efecto
	}

	viajeID, err := uuid.Parse(viajeRaw)
	if err != nil {
		return c.invalido(s, fmt.Errorf("viaje_id no es un UUID: %q", viajeRaw))
	}
	if instante == nil || instante.CheckValid() != nil {
		return c.invalido(s, fmt.Errorf("instante ausente o inválido"))
	}
	motivo, err := aplicar(viajeID, instante.AsTime().Truncate(time.Microsecond))
	if err != nil {
		return fmt.Errorf("consumidores: aplicar %s: %w", s.Tipo, err)
	}
	if motivo != "" {
		// La reentrega at-least-once hace esperables estos dos descartes: Info.
		nivel := slog.LevelWarn
		if motivo == viajes.DescarteYaAbierta || motivo == viajes.DescarteSinAbierta {
			nivel = slog.LevelInfo
		}
		c.log.Log(ctx, nivel, "operacion: evento de SIN_SENAL descartado",
			slog.String("tipo", s.Tipo), slog.String("viaje_id", viajeRaw),
			slog.String("evento_id", s.EventoID), slog.String("motivo", motivo))
	}
	return nil
}

func (c *ConsumidorSinSenal) invalido(s bus.Sobre, err error) error {
	c.log.Warn("operacion: evento de SIN_SENAL inválido, se descarta",
		slog.String("tipo", s.Tipo), slog.String("evento_id", s.EventoID), slog.Any("error", err))
	return nil
}

// leerSinSenal decodifica el payload protojson; ignora campos que una ola
// futura añada (el contrato es aditivo).
func leerSinSenal(raw []byte, dst proto.Message) error {
	return protojson.UnmarshalOptions{DiscardUnknown: true}.Unmarshal(raw, dst)
}
