-- 0009_transicion_actor.sql — quién hizo la transición (DEC-156).
-- Antes la historia no guardaba al actor: una cancelación de Operación en nombre
-- del cliente no se distinguía de la del cliente. Columna nullable y sin
-- backfill: las filas anteriores y las que escribe un proceso de sistema quedan
-- en NULL. Los GRANT de op_viajes sobre la tabla ya cubren la columna.
ALTER TABLE viajes.transicion_viaje ADD COLUMN IF NOT EXISTS actor_id TEXT;
