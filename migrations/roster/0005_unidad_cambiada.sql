-- 0005_unidad_cambiada.sql — evento `unidad.cambiada` (E2-T12, DEC-163 #16).
-- El roster publica el estado de cada unidad (vehiculo_id, activa) para que
-- `procesamiento` resuelva vehículo -> unidad sin llamar a `operacion`.
-- Aditiva e idempotente: reaplicarla no cambia nada.
--
-- cambiada_en — instante del último cambio de `vehiculo_id` o de `activa`
-- (creación incluida). Es el `cambiada_en` del evento: estrictamente creciente
-- por unidad (lo garantiza el caso de uso bajo el FOR UPDATE de la fila) y la
-- fuente de la republicación al arrancar. NULL = unidad anterior a esta
-- migración: la primera republicación le asigna su instante y queda guardado.
-- Un cambio solo de custodios o de cliente NO lo mueve.
ALTER TABLE roster.unidad
  ADD COLUMN IF NOT EXISTS cambiada_en TIMESTAMPTZ NULL;

-- outbox — el outbox de los eventos `unidad.*`: sale del esquema que los origina,
-- en la MISMA tx que el cambio (operacion.md (g), como solicitudes.outbox), sin
-- GRANT cruzado nuevo. Clave de orden = unidad_id. Refleja outbox.OutboxDDL de
-- pf-pkg-platform-go. Requiere search_path=roster en op_roster (publicador y
-- relay usan `outbox` sin calificar).
CREATE TABLE IF NOT EXISTS roster.outbox (
  id            BIGSERIAL   PRIMARY KEY,
  evento_id     UUID        NOT NULL UNIQUE,
  tipo          TEXT        NOT NULL,
  version       INT         NOT NULL DEFAULT 1,
  agregado_id   TEXT        NOT NULL,
  sensibilidad  TEXT        NOT NULL DEFAULT 'amplia',
  ocurrido_en   TIMESTAMPTZ NOT NULL,
  payload       JSONB       NOT NULL,
  trace_context JSONB       NOT NULL DEFAULT '{}'::jsonb,
  publicado     BOOLEAN     NOT NULL DEFAULT false,
  publicado_en  TIMESTAMPTZ,
  creado_en     TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS outbox_pendientes_idx
  ON roster.outbox (creado_en) WHERE publicado = false;

-- Grants aquí y no en 0002: 0002 hace REVOKE ALL sobre las tablas que existen al
-- aplicarlo, así que lo nuevo se otorga en un archivo posterior a ese REVOKE
-- (con platform-go v0.1.9 cada archivo es su propio Exec; ver CHANGELOG). Append-only: sin DELETE.
-- roster.unidad.cambiada_en queda cubierto por el grant de tabla de 0002.
GRANT SELECT, INSERT, UPDATE ON roster.outbox TO op_roster;
GRANT USAGE ON SEQUENCE roster.outbox_id_seq TO op_roster;
