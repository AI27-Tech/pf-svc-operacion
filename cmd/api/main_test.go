package main

import (
	"context"
	"testing"

	catalogos "github.com/AI27-Tech/pf-pkg-contracts/packages/api-client-go/catalogos"
	operclient "github.com/AI27-Tech/pf-pkg-contracts/packages/api-client-go/operacion"
	"github.com/AI27-Tech/pf-pkg-platform-go/outbox"
	"github.com/AI27-Tech/pf-pkg-platform-go/pgxpool"
	"github.com/AI27-Tech/pf-svc-operacion/internal/dbtest"
	"github.com/AI27-Tech/pf-svc-operacion/internal/roster"
	"github.com/AI27-Tech/pf-svc-operacion/migrations"
	"github.com/google/uuid"
)

func TestConSearchPath(t *testing.T) {
	for dsn, quiero := range map[string]string{
		"":                                     "",
		"postgres://u:p@h:5432/db":             "postgres://u:p@h:5432/db?search_path=roster",
		"postgresql://u@h/db?sslmode=disable":  "postgresql://u@h/db?search_path=roster&sslmode=disable",
		"postgres://u@h/db?search_path=viajes": "postgres://u@h/db?search_path=roster",
		"host=h dbname=db":                     "host=h dbname=db search_path=roster",
	} {
		if got := conSearchPath(dsn, "roster"); got != quiero {
			t.Errorf("conSearchPath(%q) = %q, quiero %q", dsn, got, quiero)
		}
	}
}

type atomos struct{}

func (atomos) ObtenerVehiculo(_ context.Context, id catalogos.Id) (*catalogos.Vehiculo, error) {
	return &catalogos.Vehiculo{Id: id, Tipo: catalogos.VehiculoTipoCoche, Estado: catalogos.VehiculoEstadoActiva}, nil
}
func (atomos) ObtenerCustodio(_ context.Context, id catalogos.Id) (*catalogos.Custodio, error) {
	return &catalogos.Custodio{Id: id, Estado: catalogos.CustodioEstadoActivo}, nil
}
func (atomos) ObtenerCliente(_ context.Context, id catalogos.Id) (*catalogos.Cliente, error) {
	return &catalogos.Cliente{Id: id, Estado: catalogos.ClienteEstadoActivo}, nil
}

type sinReservas struct{}

func (sinReservas) SinReservaVigente(ctx context.Context, _ uuid.UUID, fn func(context.Context) error) error {
	return fn(ctx)
}

// El pool de roster de cmd/api, abierto con la cadena que arma conSearchPath
// (la misma que usa run), publica por `outbox` sin calificar: Crear y Modificar
// funcionan y dejan su fila en roster.outbox. Sin conSearchPath fallan.
func TestPoolRosterDeCmdApiPublicaEnRosterOutbox(t *testing.T) {
	ctx := context.Background()
	dbtest.Serializar(t, ctx)
	admin, cerrar := dbtest.AdminConn(t, ctx)
	defer cerrar()
	for fase := 0; fase < 2; fase++ {
		for _, esquema := range migrations.Orden {
			archivos, _ := migrations.ArchivosDe(esquema)
			if fase == 0 {
				archivos = archivos[:1]
			} else {
				archivos = archivos[1:]
			}
			for _, f := range archivos {
				sql, err := migrations.FS.ReadFile(f)
				if err != nil {
					t.Fatal(err)
				}
				dbtest.Exec(t, ctx, admin, string(sql))
			}
		}
	}
	dbtest.Exec(t, ctx, admin, "TRUNCATE roster.unidad_custodio, roster.unidad, roster.outbox CASCADE")

	dsn := dbtest.DSN(t)
	for nombre, cadena := range map[string]string{"sin": dsn, "con": conSearchPath(dsn, "roster")} {
		pool, err := pgxpool.New(ctx, "op_roster", cadena)
		if err != nil {
			t.Fatal(err)
		}
		defer pool.Close()
		s := roster.NewServicio(pool, atomos{}, sinReservas{}, outbox.NewPublisher())
		u, err := s.Crear(ctx, operclient.UnidadEntrada{VehiculoId: uuid.New(), CustodiosIds: []uuid.UUID{uuid.New()}})
		if nombre == "sin" {
			if err == nil {
				t.Fatal("control negativo: Crear sin search_path debía fallar")
			}
			continue
		}
		if err != nil {
			t.Fatalf("Crear con search_path: %v", err)
		}
		no := false
		if _, err := s.Modificar(ctx, u.Id, operclient.UnidadModificacion{Activa: &no}); err != nil {
			t.Fatalf("Modificar con search_path: %v", err)
		}
		var n int
		if err := admin.QueryRow(ctx, `SELECT count(*) FROM roster.outbox WHERE agregado_id = $1`, u.Id.String()).Scan(&n); err != nil || n != 2 {
			t.Fatalf("filas en roster.outbox = %d (%v), quiero 2", n, err)
		}
	}
}
