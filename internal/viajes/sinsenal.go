package viajes

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/AI27-Tech/pf-pkg-platform-go/outbox"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// SIN_SENAL es la segunda condición ortogonal del viaje (DEC-166, E2-T14): vive
// en viajes.condicion_viaje igual que INCIDENCIA, la abre y la cierra el
// consumidor de sin_senal.detectado / sin_senal.recuperado (tracking) y la cierra
// también el término del viaje. Nunca cambia viaje.estado.
//
// Las cinco reglas son las del contrato (CHANGELOG tracer.55). La idempotencia
// (regla 3, llave viaje_id + tipo + instante) la dan las reglas 1, 2 y 4: no hay
// tabla de llaves aparte.

// Motivos de descarte; vacío significa que el evento se aplicó.
const (
	DescarteViajeInexistente = "el viaje no existe"
	DescarteViajeNoEnCurso   = "el viaje no está en curso"
	DescarteYaAbierta        = "ya hay una SIN_SENAL abierta (reentrega)"
	DescarteInstanteViejo    = "detectado_en no es posterior al último cerrada_en (reentrega de un ciclo cerrado)"
	DescarteSinAbierta       = "no hay SIN_SENAL abierta o recuperado_en es menor que abierta_en"
)

// AbrirSinSenal aplica sin_senal.detectado (reglas 1 y 4): abre la condición solo
// si el viaje está en curso, no hay fila abierta y detectadoEn es posterior al
// mayor cerrada_en de ese viaje. Devuelve el motivo del descarte, o "" si abrió.
// Bloquea la fila del viaje para serializarse con una transición a CERRADO: así
// no queda abierta una condición en un viaje que ya terminó.
func (s *Servicio) AbrirSinSenal(ctx context.Context, viajeID uuid.UUID, detectadoEn time.Time) (string, error) {
	tx, err := s.tx.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var estado string
	err = tx.QueryRow(ctx, `SELECT estado FROM viajes.viaje WHERE id = $1 FOR UPDATE`, viajeID).Scan(&estado)
	if errors.Is(err, pgx.ErrNoRows) {
		return DescarteViajeInexistente, nil
	}
	if err != nil {
		return "", fmt.Errorf("operacion: leer viaje para SIN_SENAL: %w", err)
	}
	switch estado {
	case "EN_EMBARQUE", "EN_TRANSITO", "EN_DESTINO", "EN_DESCARGA":
	default:
		return DescarteViajeNoEnCurso, nil
	}

	var (
		abierta      bool
		ultimoCierre *time.Time
	)
	if err := tx.QueryRow(ctx,
		`SELECT COALESCE(bool_or(cerrada_en IS NULL), false), max(cerrada_en)
		   FROM viajes.condicion_viaje WHERE viaje_id = $1 AND tipo = 'SIN_SENAL'`, viajeID,
	).Scan(&abierta, &ultimoCierre); err != nil {
		return "", fmt.Errorf("operacion: leer SIN_SENAL previa: %w", err)
	}
	if abierta {
		return DescarteYaAbierta, nil
	}
	if ultimoCierre != nil && !detectadoEn.After(*ultimoCierre) {
		return DescarteInstanteViejo, nil
	}

	id := uuid.New()
	if _, err := tx.Exec(ctx,
		`INSERT INTO viajes.condicion_viaje (id, viaje_id, tipo, abierta_en) VALUES ($1, $2, 'SIN_SENAL', $3)`,
		id, viajeID, detectadoEn,
	); err != nil {
		if esViolacionUnicidad(err) { // carrera con otra réplica: ya quedó abierta
			return DescarteYaAbierta, nil
		}
		return "", fmt.Errorf("operacion: abrir SIN_SENAL: %w", err)
	}
	if err := s.pub.Publish(ctx, tx, outbox.Event{
		Tipo:       "viaje.condicion_abierta",
		Version:    1,
		AgregadoID: viajeID.String(),
		Payload: map[string]any{
			"viaje_id":     viajeID.String(),
			"condicion_id": id.String(),
			"tipo":         "SIN_SENAL",
			"abierta_en":   detectadoEn.UTC(),
		},
	}); err != nil {
		return "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", fmt.Errorf("operacion: commit abrir SIN_SENAL: %w", err)
	}
	return "", nil
}

// CerrarSinSenal aplica sin_senal.recuperado (regla 2): cierra la condición solo
// si hay fila abierta y recuperadoEn >= abierta_en. Si no (sin fila abierta,
// viaje ya terminal, o reentrega de un ciclo anterior) devuelve el motivo y no
// escribe nada.
func (s *Servicio) CerrarSinSenal(ctx context.Context, viajeID uuid.UUID, recuperadoEn time.Time) (string, error) {
	tx, err := s.tx.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	motivo, err := s.cerrarSinSenal(ctx, tx, viajeID, recuperadoEn, true)
	if err != nil || motivo != "" {
		return motivo, err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", fmt.Errorf("operacion: commit cerrar SIN_SENAL: %w", err)
	}
	return "", nil
}

// cerrarSinSenalPorTermino es la regla 5: al terminar el viaje se cierra la
// condición abierta en la MISMA tx de la transición, con cerrada_en =
// max(instante, abierta_en). Sin condición abierta no hace nada.
func (s *Servicio) cerrarSinSenalPorTermino(ctx context.Context, tx pgx.Tx, viajeID uuid.UUID, instante time.Time) error {
	_, err := s.cerrarSinSenal(ctx, tx, viajeID, instante, false)
	return err
}

// cerrarSinSenal cierra la SIN_SENAL abierta con cerrada_en = max(instante,
// abierta_en) y publica viaje.condicion_cerrada en la misma tx. Con
// exigeOrden (regla 2) una apertura posterior al instante no se cierra; sin él
// (regla 5) el max basta para que cerrada_en nunca quede antes de abierta_en.
func (s *Servicio) cerrarSinSenal(ctx context.Context, tx pgx.Tx, viajeID uuid.UUID, instante time.Time, exigeOrden bool) (string, error) {
	var (
		id      uuid.UUID
		cerrada time.Time
	)
	err := tx.QueryRow(ctx,
		`UPDATE viajes.condicion_viaje SET cerrada_en = GREATEST($2::timestamptz, abierta_en)
		  WHERE viaje_id = $1 AND tipo = 'SIN_SENAL' AND cerrada_en IS NULL
		    AND (NOT $3 OR abierta_en <= $2::timestamptz)
		 RETURNING id, cerrada_en`, viajeID, instante.UTC(), exigeOrden,
	).Scan(&id, &cerrada)
	if errors.Is(err, pgx.ErrNoRows) {
		return DescarteSinAbierta, nil
	}
	if err != nil {
		return "", fmt.Errorf("operacion: cerrar SIN_SENAL: %w", err)
	}
	if err := s.pub.Publish(ctx, tx, outbox.Event{
		Tipo:       "viaje.condicion_cerrada",
		Version:    1,
		AgregadoID: viajeID.String(),
		Payload: map[string]any{
			"viaje_id":     viajeID.String(),
			"condicion_id": id.String(),
			"tipo":         "SIN_SENAL",
			"cerrada_en":   cerrada.UTC(),
		},
	}); err != nil {
		return "", err
	}
	return "", nil
}
