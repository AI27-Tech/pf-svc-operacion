package migrations_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/AI27-Tech/pf-pkg-platform-go/migrate"
	"github.com/AI27-Tech/pf-svc-operacion/internal/dbtest"
	"github.com/AI27-Tech/pf-svc-operacion/migrations"
)

// TestRosterOutboxSobreviveAReaplicar aplica el módulo con migrate.Aplicar (el 0002
// de roster hace REVOKE ALL y el 0005 re-otorga; con platform-go v0.1.9 cada
// archivo es su propio Exec, así que entre uno y otro hay una ventana sin grants
// que solo importa con tráfico vivo) dos veces y comprueba que los grants de roster.outbox y roster.unidad.cambiada_en no se
// pierden, que los datos sobreviven y que op_roster no puede borrar del outbox.
func TestRosterOutboxSobreviveAReaplicar(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	dbtest.Serializar(t, ctx)
	admin, closeAdmin := dbtest.AdminConn(t, ctx)
	defer closeAdmin()

	roles := []string{"op_viajes", "op_asignacion", "op_bitacora", "op_auditoria", "op_roster", "op_solicitudes"}
	esquemas := []string{"viajes", "asignacion", "bitacora", "auditoria", "roster", "solicitudes"}
	limpiar := func() {
		for _, s := range esquemas {
			dbtest.Exec(t, ctx, admin, fmt.Sprintf("DROP SCHEMA IF EXISTS %s CASCADE", s))
		}
		for _, r := range roles {
			dbtest.Exec(t, ctx, admin, fmt.Sprintf("DROP ROLE IF EXISTS %s", r))
		}
	}
	limpiar()
	defer limpiar()

	mod := migrate.Modulo{Nombre: "operacion"}
	for _, e := range migrations.Orden {
		mod.Esquemas = append(mod.Esquemas, migrate.Esquema{Nombre: e, Rol: migrations.RolPorEsquema[e], FS: migrations.FS, Dir: e})
	}
	aplicar := func() {
		t.Helper()
		if err := migrate.Aplicar(ctx, mod, func(string) (migrate.Ejecutor, error) { return admin, nil }); err != nil {
			t.Fatalf("migrate.Aplicar: %v", err)
		}
	}
	acl := func() string {
		t.Helper()
		var s string
		if err := admin.QueryRow(ctx,
			`SELECT string_agg(c.relname || ':' || a.grantee::regrole::text || ':' || a.privilege_type, ';' ORDER BY c.relname, a.grantee::regrole::text, a.privilege_type)
			   FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace, aclexplode(c.relacl) a
			  WHERE n.nspname = 'roster' AND c.relkind IN ('r', 'S')`).Scan(&s); err != nil {
			t.Fatalf("leer ACL de roster: %v", err)
		}
		return s
	}

	aplicar()
	primera := acl()
	dbtest.Exec(t, ctx, admin,
		`INSERT INTO roster.unidad (id, tipo, vehiculo_id, cambiada_en) VALUES ('77777777-7777-7777-7777-777777777777', 'patrulla', 'veh-1', '2026-12-04 12:00:00.000001+00')`)
	aplicar()
	if segunda := acl(); segunda != primera {
		t.Errorf("la segunda aplicación cambió los grants de roster:\n 1: %s\n 2: %s", primera, segunda)
	}

	pool, cerrar := dbtest.PoolAs(t, ctx, "op_roster", "roster")
	defer cerrar()
	mustExec(t, ctx, pool,
		`INSERT INTO outbox (evento_id, tipo, agregado_id, ocurrido_en, payload) VALUES (gen_random_uuid(), 'unidad.cambiada', 'u', now(), '{}')`,
		"op_roster debe poder escribir roster.outbox (con el id de la secuencia) tras reaplicar")
	mustExec(t, ctx, pool, `UPDATE outbox SET publicado = true, publicado_en = now()`, "op_roster (relay) debe poder marcar publicado")
	mustDenegar(t, ctx, pool, `DELETE FROM roster.outbox`, "permission denied for table outbox", "op_roster NO debe borrar del outbox (append-only)")
	mustExec(t, ctx, pool, `UPDATE roster.unidad SET cambiada_en = cambiada_en + interval '1 microsecond'`, "op_roster debe poder mover cambiada_en")

	var c string
	if err := admin.QueryRow(ctx, `SELECT to_char(cambiada_en AT TIME ZONE 'UTC', 'HH24:MI:SS.US') FROM roster.unidad`).Scan(&c); err != nil || c != "12:00:00.000002" {
		t.Errorf("cambiada_en tras reaplicar = %q (err %v), se esperaba 12:00:00.000002", c, err)
	}
	// op_asignacion sigue leyendo el roster y no toca el outbox del roster.
	poolAsig, cerrarAsig := dbtest.PoolAs(t, ctx, "op_asignacion", "")
	defer cerrarAsig()
	mustExec(t, ctx, poolAsig, `SELECT id, cambiada_en FROM roster.unidad`, "op_asignacion debe seguir leyendo roster.unidad")
	mustDenegar(t, ctx, poolAsig, `SELECT 1 FROM roster.outbox`, "permission denied for table outbox", "op_asignacion NO debe leer roster.outbox")
}
