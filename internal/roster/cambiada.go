package roster

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	eventosv1 "github.com/AI27-Tech/pf-pkg-contracts/packages/api-client-go/eventos/ai27/eventos/v1"
	"github.com/AI27-Tech/pf-pkg-platform-go/outbox"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// TipoUnidadCambiada es el tipo del evento (registro.tipos.yaml, tracer.53).
const TipoUnidadCambiada = "unidad.cambiada"

// siguienteCambio fecha un cambio de la unidad: el reloj a microsegundos (la
// precisión de timestamptz) y, si no supera al último `cambiada_en` publicado
// de esa unidad, ese último + 1 µs. El contrato exige `cambiada_en`
// ESTRICTAMENTE creciente por unidad_id: es la clave de idempotencia del
// consumidor, así que dos estados de una unidad nunca pueden compartirla.
//
// Los escritores de una misma unidad (Crear, Modificar, Republicar) se
// serializan por la fila FOR UPDATE; el relay publica por `creado_en`, así que
// un `cambiada_en` mayor puede salir antes que uno menor: el contrato lo tolera
// (el consumidor conserva la secuencia y es idempotente por unidad_id+cambiada_en).
// shortcut: un reloj adelantado fija cambiada_en en el futuro y la monotonía lo arrastra; subir a un tope o a now() de la base si se observa
func siguienteCambio(ahora time.Time, previo *time.Time) time.Time {
	t := ahora.UTC().Truncate(time.Microsecond)
	if previo != nil && !t.After(*previo) {
		return previo.Add(time.Microsecond)
	}
	return t
}

// publicarCambio escribe `unidad.cambiada` en roster.outbox dentro de tx, con el
// estado completo de la unidad. `cambiada` es el instante del cambio (en una
// republicación, el original); `ocurrido` es el `Sobre.ocurrido_en`.
func (s *Servicio) publicarCambio(ctx context.Context, tx pgx.Tx, id uuid.UUID, vehiculo string, activa bool, cambiada, ocurrido time.Time) error {
	// EmitUnpopulated: `activa=false` viaja explícito, no como campo ausente.
	cuerpo, err := protojson.MarshalOptions{UseProtoNames: true, EmitUnpopulated: true}.Marshal(&eventosv1.UnidadCambiada{
		UnidadId:   id.String(),
		VehiculoId: vehiculo,
		Activa:     activa,
		CambiadaEn: timestamppb.New(cambiada),
	})
	if err != nil {
		return fmt.Errorf("operacion: serializar %s: %w", TipoUnidadCambiada, err)
	}
	return s.pub.Publish(ctx, tx, outbox.Event{
		Tipo:         TipoUnidadCambiada,
		Version:      1,
		AgregadoID:   id.String(), // clave de orden = unidad_id
		Sensibilidad: outbox.SensibilidadAmplia,
		OcurridoEn:   ocurrido,
		Payload:      json.RawMessage(cuerpo),
	})
}

// Republicar escribe de nuevo, para cada unidad, el estado vigente con el MISMO
// evento y su `cambiada_en` original (estado inicial de `procesamiento`, DEC-163
// #16). Devuelve cuántas unidades republicó.
//
// Una unidad sin `cambiada_en` (anterior a la migración 0005) recibe el instante
// de esta corrida, única excepción a "nunca now()", y queda guardado: las
// corridas siguientes ya no lo mueven. Cada unidad va en su transacción con la
// fila bloqueada FOR UPDATE, la misma que toma Modificar: la republicación lee
// el estado vigente y un cambio concurrente sale después con un `cambiada_en`
// mayor. Repetirla no cambia ningún dato del roster; solo agrega filas al outbox,
// que el consumidor descarta por (unidad_id, cambiada_en).
//
// Una falla en una unidad no frena a las demás; se devuelve el primer error.
// El worker reintenta solo las que fallaron (republicar).
func (s *Servicio) Republicar(ctx context.Context) (int, error) {
	n, _, err := s.republicar(ctx, nil)
	return n, err
}

// republicar republica `ids`, o todas las unidades si ids es nil. Devuelve cuántas
// salieron, cuáles fallaron y el primer error. Si falla el listado, no hay
// fallidas que nombrar (nil) y el siguiente intento vuelve a listar todo.
func (s *Servicio) republicar(ctx context.Context, ids []uuid.UUID) (int, []uuid.UUID, error) {
	if ids == nil {
		lectura, err := s.tx.Begin(ctx)
		if err != nil {
			return 0, nil, fmt.Errorf("operacion: abrir lectura para republicar unidades: %w", err)
		}
		rows, err := lectura.Query(ctx, `SELECT id FROM roster.unidad ORDER BY id`)
		if err != nil {
			_ = lectura.Rollback(ctx)
			return 0, nil, fmt.Errorf("operacion: listar unidades para republicar: %w", err)
		}
		ids, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		_ = lectura.Rollback(ctx) // solo lectura
		if err != nil {
			return 0, nil, fmt.Errorf("operacion: leer unidades para republicar: %w", err)
		}
	}

	var (
		primero  error
		fallidas []uuid.UUID
		n        int
	)
	for _, id := range ids {
		if err := s.republicarUna(ctx, id); err != nil {
			if primero == nil {
				primero = fmt.Errorf("operacion: republicar unidad %s: %w", id, err)
			}
			fallidas = append(fallidas, id)
			continue
		}
		n++
	}
	return n, fallidas, primero
}

func (s *Servicio) republicarUna(ctx context.Context, id uuid.UUID) error {
	tx, err := s.tx.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var (
		vehiculo string
		activa   bool
		cambiada *time.Time
	)
	err = tx.QueryRow(ctx,
		`SELECT vehiculo_id, activa, cambiada_en FROM roster.unidad WHERE id = $1 FOR UPDATE`, id,
	).Scan(&vehiculo, &activa, &cambiada)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // la borraron entre la lista y el bloqueo: nada que republicar
	}
	if err != nil {
		return err
	}
	ahora := s.now().UTC().Truncate(time.Microsecond)
	if cambiada == nil {
		if _, err := tx.Exec(ctx, `UPDATE roster.unidad SET cambiada_en = $2 WHERE id = $1`, id, ahora); err != nil {
			return err
		}
		cambiada = &ahora
	}
	if err := s.publicarCambio(ctx, tx, id, vehiculo, activa, *cambiada, ahora); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// intervaloReintento es la espera entre intentos si la republicación falla.
const intervaloReintento = 30 * time.Second

// WorkerRepublicacion es el worker embebido (ADR 29 §6) que republica el estado
// inicial de las unidades al arrancar el módulo: corre Republicar una vez y,
// si falla, la reintenta cada intervalo hasta lograrla; luego espera a ctx.
type WorkerRepublicacion struct {
	s         *Servicio
	intervalo time.Duration

	mu  sync.Mutex
	err error // resultado del último intento; arranca "pendiente" hasta el primero
}

var errRepublicacionPendiente = errors.New("operacion: republicación de unidades pendiente")

// NuevoWorkerRepublicacion crea el worker. intervalo <= 0 usa intervaloReintento.
func NuevoWorkerRepublicacion(s *Servicio, intervalo time.Duration) *WorkerRepublicacion {
	if intervalo <= 0 {
		intervalo = intervaloReintento
	}
	return &WorkerRepublicacion{s: s, intervalo: intervalo, err: errRepublicacionPendiente}
}

func (w *WorkerRepublicacion) Name() string { return "republicacion:unidad.cambiada" }

// Ready falla hasta que la primera republicación termina bien, y de nuevo si un
// reintento falla; se recupera con el siguiente intento.
func (w *WorkerRepublicacion) Ready(context.Context) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.err
}

// Run republica al arrancar, reintenta si falla y bloquea hasta que ctx se cancele.
func (w *WorkerRepublicacion) Run(ctx context.Context) error {
	var ids []uuid.UUID // nil = todas; tras un fallo parcial, solo las fallidas
	for {
		_, fallidas, err := w.s.republicar(ctx, ids)
		ids = fallidas
		if ctx.Err() != nil {
			return nil
		}
		w.mu.Lock()
		w.err = err
		w.mu.Unlock()
		if err == nil {
			<-ctx.Done()
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(w.intervalo):
		}
	}
}
