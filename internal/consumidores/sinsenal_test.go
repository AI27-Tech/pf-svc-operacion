package consumidores_test

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/AI27-Tech/pf-pkg-platform-go/bus"
	"github.com/AI27-Tech/pf-svc-operacion/internal/consumidores"
	"github.com/AI27-Tech/pf-svc-operacion/internal/viajes"
	"github.com/google/uuid"
)

type condFake struct {
	abre, cierra []time.Time
	motivo       string
}

func (f *condFake) AbrirSinSenal(_ context.Context, _ uuid.UUID, t time.Time) (string, error) {
	f.abre = append(f.abre, t)
	return f.motivo, nil
}
func (f *condFake) CerrarSinSenal(_ context.Context, _ uuid.UUID, t time.Time) (string, error) {
	f.cierra = append(f.cierra, t)
	return f.motivo, nil
}

func sobreSS(tipo, payload string) bus.Sobre {
	return bus.Sobre{EventoID: "e1", Tipo: tipo, Payload: []byte(payload)}
}

func TestSinSenalAplicaDetectadoYRecuperado(t *testing.T) {
	f := &condFake{}
	c := consumidores.NuevoConsumidorSinSenal(f, nil)
	v := uuid.New().String()
	ctx := context.Background()

	if err := c.Procesar(ctx, sobreSS("sin_senal.detectado",
		`{"viaje_id":"`+v+`","unidades_ids":["u1"],"detectado_en":"2026-12-07T10:00:00.123456789Z"}`)); err != nil {
		t.Fatal(err)
	}
	if err := c.Procesar(ctx, sobreSS("sin_senal.recuperado",
		`{"viaje_id":"`+v+`","recuperado_en":"2026-12-07T10:05:00Z","campo_futuro":1}`)); err != nil {
		t.Fatal(err)
	}
	if len(f.abre) != 1 || len(f.cierra) != 1 {
		t.Fatalf("abre=%d cierra=%d, want 1 y 1", len(f.abre), len(f.cierra))
	}
	// Se trunca a microsegundos, la precisión de timestamptz.
	if want := time.Date(2026, 12, 7, 10, 0, 0, 123456000, time.UTC); !f.abre[0].Equal(want) {
		t.Errorf("detectado_en = %v, want %v", f.abre[0], want)
	}
}

func TestSinSenalInvalidosSeDescartanConLog(t *testing.T) {
	casos := map[string]string{
		"json roto":        `{`,
		"sin viaje_id":     `{"detectado_en":"2026-12-07T10:00:00Z"}`,
		"viaje_id no uuid": `{"viaje_id":"x","detectado_en":"2026-12-07T10:00:00Z"}`,
		"sin instante":     `{"viaje_id":"` + uuid.New().String() + `"}`,
	}
	for nombre, payload := range casos {
		t.Run(nombre, func(t *testing.T) {
			var buf bytes.Buffer
			f := &condFake{}
			c := consumidores.NuevoConsumidorSinSenal(f, slog.New(slog.NewTextHandler(&buf, nil)))
			if err := c.Procesar(context.Background(), sobreSS("sin_senal.detectado", payload)); err != nil {
				t.Fatalf("un evento inválido se acusa sin error: %v", err)
			}
			if len(f.abre) != 0 {
				t.Fatal("un evento inválido no debe abrir nada")
			}
			if !strings.Contains(buf.String(), "inválido") {
				t.Errorf("falta el log del descarte: %q", buf.String())
			}
		})
	}
}

func TestSinSenalDescarteDeReglaSeLoguea(t *testing.T) {
	var buf bytes.Buffer
	f := &condFake{motivo: "ya hay una SIN_SENAL abierta"}
	c := consumidores.NuevoConsumidorSinSenal(f, slog.New(slog.NewTextHandler(&buf, nil)))
	if err := c.Procesar(context.Background(), sobreSS("sin_senal.detectado",
		`{"viaje_id":"`+uuid.New().String()+`","detectado_en":"2026-12-07T10:00:00Z"}`)); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "descartado") {
		t.Errorf("falta el log del descarte: %q", buf.String())
	}
}

// La reentrega at-least-once hace esperables DescarteYaAbierta y DescarteSinAbierta:
// van en Info. Los demás descartes siguen en Warn.
func TestSinSenalNivelDelDescarte(t *testing.T) {
	casos := map[string]string{
		viajes.DescarteYaAbierta:        "level=INFO",
		viajes.DescarteSinAbierta:       "level=INFO",
		viajes.DescarteViajeNoEnCurso:   "level=WARN",
		viajes.DescarteViajeInexistente: "level=WARN",
	}
	for motivo, nivel := range casos {
		var buf bytes.Buffer
		c := consumidores.NuevoConsumidorSinSenal(&condFake{motivo: motivo}, slog.New(slog.NewTextHandler(&buf, nil)))
		if err := c.Procesar(context.Background(), sobreSS("sin_senal.detectado",
			`{"viaje_id":"`+uuid.New().String()+`","detectado_en":"2026-12-07T10:00:00Z"}`)); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(buf.String(), nivel) {
			t.Errorf("motivo %q: want %s, got %q", motivo, nivel, buf.String())
		}
	}
}

func TestSinSenalIgnoraOtroTipo(t *testing.T) {
	f := &condFake{}
	c := consumidores.NuevoConsumidorSinSenal(f, nil)
	if err := c.Procesar(context.Background(), sobreSS("catalogo.actualizado", `{}`)); err != nil {
		t.Fatal(err)
	}
	if len(f.abre)+len(f.cierra) != 0 {
		t.Fatal("un tipo ajeno no debe aplicar nada")
	}
}
