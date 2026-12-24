# CHANGELOG

## 2026-12-23 18:00 — README al estado real de `pf-op-d`

**Para quién:** quien se incorpora al repo o lo opera. Solo documentación; sin cambio de código ni de contrato.

**Cambios:**
- Quita el estado «scaffolding inicial» y las tablas de brechas contra `tracer.3` y de decisiones «pendientes», ya resueltas. El README fija `tracer.60` y plataforma `v0.1.18`.
- Corrige los estados del viaje (10, no 13) y agrega el módulo `solicitudes`, los outboxes de `roster` y `solicitudes` y los cinco consumidores durables (`catalogo`, `alcance`, `emergencia`, `sin_senal`, `sesion.revocada`).
- Documenta el tracto vigente del viaje (`Viaje.tracto`, DEC-167 #6, DEC-187 #3).
- Agrega las rutas HTTP, las migraciones, las pruebas y el CI (`OPERACION_TEST_DB`) y aclara que `cmd/api` standalone no monta rutas de negocio.

**Archivos modificados:** `README.md`, `CHANGELOG.md`

## 2026-12-23 — Adopta api-client-go `v0.1.0-tracer.60` (bump por scripts/bump-contratos.sh)

**Cambios:**
- `go.mod` sube `api-client-go` de `v0.1.0-tracer.20.0.20261223184101-099384269980` a `v0.1.0-tracer.60` (ref `v0.1.0-tracer.60`). `go build` y `go vet` sin cambios de código.

## 2026-12-23 12:00 — `operacion`: `Viaje.tracto` en `listarViajes` y `obtenerViaje`; `crearViaje` guarda el tracto (DEC-167 #6, DEC-187 #3)

**Para quién:** `pf-svc-bff` y los frontends, que leen el tracto vigente del viaje sin pedir la ficha.

**Cambios:**
- **Pin de contratos** `api-client-go` de `v0.1.0-tracer.55` a la pseudo-versión de desarrollo del commit `099384269980` de `pf-contracts-d` (ola `tracer.60`, PR #213). Se re-pinea al freeze `v0.1.0-tracer.60` antes de promover. Ningún otro módulo AI27 cambia; `go build ./...` pasa sin renombres de enum.
- **Lectura:** `listarViajes` y `obtenerViaje` llenan `tracto` desde las cinco columnas `tracto_*` de `viajes.viaje`; también cancelar, ETA y fecha/hora, por compartir `leerViaje`. `transicionarViaje` y `registrarDescarga` arman su propio `Viaje` y lo siguen devolviendo `null` (el contrato lo permite). Es `null` si las cinco están vacías o en blanco: se limpia al leer, porque la aprobación copia el tracto de la solicitud tal cual. Como la ficha escribe en esas mismas columnas, el tracto de la ficha sobrescribe al de la solicitud.
- **Defecto:** `crearViaje` descartaba `tracto` de `CrearViajeEntrada`. Ahora lo guarda con el mismo tratamiento que la ficha (texto vacío o de solo espacios ⇒ NULL) y lo devuelve en la respuesta.
- `ficha.go` extrae `tractoONil` y `tractoLimpio`, que ahora comparten la ficha y el viaje.
- **Pruebas:** `TestTractoVigenteEnViaje` (integración con BD): tracto copiado al aprobar, sobrescrito y borrado por la ficha, solicitud con tracto en blanco (⇒ `null`), viaje sin tracto, y `crearViaje` con tracto.

**Archivos modificados:** `go.mod`, `go.sum`, `internal/viajes/{servicio,ficha}.go`, `tracto_integration_test.go`, `CHANGELOG.md`

## 2026-12-21 16:50 — Plataforma `v0.1.18`: el `Ready` de la difusión Redis ya no cae por un corte posterior (PR #73 de plataforma)

**Para quién:** quien opera el servicio y lee `/ready`. Sin cambio de contrato ni de lógica propia.

**Cambios:** `pf-pkg-platform-go` sube de `v0.1.9` a `v0.1.18`. Desde esa versión el `Ready` de la difusión Redis no hace Ping: falla solo hasta confirmar la primera suscripción, y una pérdida posterior de Redis no pone `/ready` en 503. La degradación la cubre el fallback por frescura de 15 s (ADR 26 §5). `go build ./...` pasa sin renombres de constantes. Se corrige el comentario de `Ready` del reconstructor de revocación, que decía que la réplica volvía a not-ready al perder el canal. En `internal/alcance/reconstructor.go` el comentario de `Ready` aclara que su suscripción es la cola durable, no Redis.

**Archivos modificados:** `go.mod`, `go.sum`, `internal/autorizacion/reconstructor.go`, `internal/alcance/reconstructor.go`, `CHANGELOG.md`

## 2026-12-08 12:00 — `operacion`: pruebas de concurrencia y de terminales para `SIN_SENAL` y descartes por reentrega en Info (E2-T14, DEC-166 #15)

**Para quién:** quien mantiene `operacion` y quien opera los logs del consumidor `operacion-sin-senal`.

**Cambios:**
- **Prueba concurrente** `TestSinSenalCarreraConCierre`: `AbrirSinSenal` contra `Transicionar` a `CERRADO` lanzados a la vez, 50 iteraciones. El viaje siempre termina `CERRADO` sin fila `SIN_SENAL` abierta; si el detectado ganó, su fila queda cerrada con un solo `viaje.condicion_cerrada`; si perdió, se descarta sin escribir. Se verificó que falla al quitar el `FOR UPDATE` de `AbrirSinSenal` y al quitar el cierre por término. Corrida local: 48 veces ganó la apertura y 2 el cierre.
- **Prueba de terminales** `TestTerminalDesdeEnCursoCierraSinSenal`: recorre las aristas del contrato desde un estado en curso hacia un estado terminal y exige que el destino cierre la condición (hoy solo `CERRADO`). Falla si una ola futura permite cancelar un viaje en curso.
- **Log del consumidor:** los descartes `DescarteYaAbierta` y `DescarteSinAbierta`, esperables con entrega at-least-once, pasan de `Warn` a `Info`. Los demás descartes siguen en `Warn`. Con prueba de nivel.
- Sin cambio de comportamiento fuera del nivel de log. No se encontró ningún bug.

**Archivos modificados:** `internal/consumidores/{sinsenal,sinsenal_test}.go`, `internal/viajes/sinsenal_integration_test.go`, `internal/viajes/sinsenal_terminales_test.go`.

## 2026-12-07 17:30 — `operacion`: consume `sin_senal.detectado` y `sin_senal.recuperado` y abre y cierra la condición `SIN_SENAL` (E2-T14, DEC-166)

**Para quién:** `pf-svc-core` (cablea el consumidor durable nuevo), `pf-svc-procesamiento` (productor de los eventos), `pf-svc-bff` y el panel interno (ven la condición en `condiciones_activas`), y quien opera la base.

**Cambios:**
- **Pin del contrato** de `v0.1.0-tracer.53` a `v0.1.0-tracer.55`. `go build ./...` y `go vet ./...` pasan sin renombres de constantes de enum (git-workflow §8); `go mod tidy` no mueve otro módulo AI27-Tech.
- **Consumidor durable `operacion-sin-senal`** (`internal/consumidores/sinsenal.go`, sensibilidad amplia): decodifica `SinSenalDetectado` y `SinSenalRecuperado` (protojson). Un evento inválido (payload ilegible, `viaje_id` que no es UUID, instante ausente o fuera de rango) o descartado por las reglas se acusa con `slog.Warn` y sin escribir; solo un error de base se devuelve para reintentar. Los instantes se truncan a µs, la precisión de `timestamptz`.
- **Condición `SIN_SENAL`** en `viajes.condicion_viaje`, como las incidencias (`internal/viajes/sinsenal.go`). Sin migración: la tabla ya admitía el tipo. Abrir y cerrar publican `viaje.condicion_abierta` y `viaje.condicion_cerrada` (con `tipo` `SIN_SENAL`) por el outbox de `viajes`, en la misma transacción. Nunca cambia `viaje.estado`.
- **Las cinco reglas del contrato:** (1) `detectado` solo con el viaje en curso (`EN_EMBARQUE`, `EN_TRANSITO`, `EN_DESTINO`, `EN_DESCARGA`), sin fila abierta y con `detectado_en` posterior al mayor `cerrada_en`; (2) `recuperado` solo con fila abierta y `recuperado_en` >= `abierta_en`, si no se descarta; (3) llave (`viaje_id`, tipo, instante), que dan las reglas 1, 2 y 4 sin tabla de llaves; (4) un `detectado` reentregado tras su `recuperado` se descarta por `cerrada_en`; (5) al pasar el viaje a `CERRADO` la condición se cierra en la misma transacción de `Transicionar` con `cerrada_en` = max(instante, `abierta_en`). `abrir` bloquea la fila del viaje (`FOR UPDATE`) para no dejar una condición abierta en un viaje que termina al mismo tiempo.
- **`CANCELADO_POR_CLIENTE` no cierra nada:** solo se llega desde estados previos al curso, donde `SIN_SENAL` nunca se abre, y esa transacción es de `op_asignacion`, sin GRANT sobre `condicion_viaje` (no se agrega ninguno).
- **Visibilidad:** `condiciones_activas` del detalle interno incluye `SIN_SENAL` con el alcance que ya aplica `ObtenerViaje` (monitorista por clientes, supervisor, coordinador, jefe operativo y administrador). El cliente no la ve: `ObtenerViaje` la quita de `CondicionesActivas` cuando la audiencia es Cliente, y `listarIncidencias` e `incidenciasAbiertas` ya filtran `tipo = 'INCIDENCIA'` (el seguimiento del cliente en `bff` solo usa `IncidenciasActivas`).
- Pruebas: reentrega del `detectado` y del `recuperado`, `detectado` reentregado tras el `recuperado`, orden invertido (`recuperado` sin fila abierta y con `recuperado_en` < `abierta_en`), viaje que no está en curso o no existe, cierre por término del viaje (incluido `abierta_en` posterior al reloj) y el consumidor con eventos inválidos, descartados y de otro tipo; el cliente no recibe `SIN_SENAL` y el interno sí.
- **Despliegue:** la suscripción nueva exige que el fanout acepte `sin_senal.*` (nota de despliegue del contrato). `mensajeria` y `reportes` reciben por primera vez `viaje.condicion_abierta` y `viaje.condicion_cerrada` con `SIN_SENAL` y deben tolerarlo.
- **Limitación conocida:** si un `recuperado` llega ANTES que su `detectado` (orden invertido entre eventos del mismo viaje), el contrato manda descartarlo y la condición queda abierta hasta el siguiente `recuperado` o el término del viaje. El bus ordena por `viaje_id`, así que no debería ocurrir.

**Archivos modificados:** `go.mod`, `go.sum`, `operacion.go`, `consultas_integration_test.go`, `internal/viajes/{sinsenal,transicion}.go`, `internal/viajes/sinsenal_integration_test.go`, `internal/consumidores/{sinsenal,sinsenal_test,doc}.go`.

## 2026-12-04 16:40 — `roster`: publica `unidad.cambiada` y la republica al arrancar (E2-T12 PR 3, DEC-163 #16)

**Para quién:** `pf-svc-core` (acción obligatoria al subir este pin, abajo), `pf-svc-procesamiento` (consumidor) y quien opera la base.

**Cambios:**
- **Pin del contrato** a `v0.1.0-tracer.53`. `go build ./...` y `go vet ./...` pasan sin renombres de constantes de enum (git-workflow §8). `go mod tidy` pasa `oapi-codegen/runtime` de indirecto a directo.
- **`unidad.cambiada`** (agregado `unidad_id`; `unidad_id`, `vehiculo_id`, `activa`, `cambiada_en`; sensibilidad amplia) en la MISMA transacción que el cambio, en dos puntos de escritura: `roster.Crear` y `roster.Modificar` cuando cambia `vehiculo_id` o `activa` (desactivar y reactivar incluidos). Un cambio solo de custodios o de `cliente_id` no publica ni mueve `cambiada_en`; repetir el mismo vehículo o el mismo `activa` tampoco. Son los únicos caminos que escriben esos campos: operacion no propaga la baja de un vehículo del catálogo al roster (su consumidor de `catalogo.actualizado` solo invalida caché). El cuerpo es el `UnidadCambiada` generado serializado con `protojson` (`activa: false` va explícito).
- **`cambiada_en` estrictamente creciente por unidad**: reloj truncado a µs; si no supera al último guardado de esa unidad, ese último + 1 µs. El último se lee con la fila bloqueada `FOR UPDATE`, así que dos cambios concurrentes de la misma unidad no empatan.
- **Migración `roster/0005_unidad_cambiada.sql`** (aditiva e idempotente): columna `roster.unidad.cambiada_en` (NULL en unidades anteriores) y `roster.outbox` con sus grants (`SELECT, INSERT, UPDATE` y la secuencia, sin `DELETE`). Los grants van en 0005 y no en 0002 porque 0002 hace `REVOKE ALL` y 0005 corre después. Sin GRANT cruzado nuevo: el outbox del roster es del esquema `roster`, como `solicitudes.outbox`.
- **Republicación al arrancar**: worker `republicacion:unidad.cambiada` (con `Deps.BusPublisher`, junto al relay `outbox-relay:roster`). Por unidad, en su transacción y con la fila bloqueada, vuelve a publicar el estado vigente con su `cambiada_en` guardado. Una unidad sin `cambiada_en` recibe el instante de esa primera corrida (única excepción a «nunca now()») y queda guardado. Repetirla no mueve datos del roster; agrega una fila de outbox por unidad, que el consumidor descarta por (`unidad_id`, `cambiada_en`). Si falla, reintenta cada 30 s (solo las unidades fallidas) y `Ready` falla hasta lograrla.
- **Requisito de despliegue:** el rol `op_roster` necesita `search_path=roster` (publicador y relay usan `outbox` sin calificar). En `pf-svc-core`, `cmd/migrate` debe agregar `{"op_roster", "roster"}` a `searchPathPorRol` ANTES de subir este pin; sin eso `crearUnidad` y `modificarUnidad` fallan al publicar.
- **`Ready` del worker de republicación** falla desde el arranque hasta que la primera republicación termina bien (antes valía nil y el pod quedaba listo antes de intentarla) y vuelve a fallar si un reintento falla. El reintento repite solo las unidades que fallaron, no las N.
- **`cmd/api` standalone:** su pool de roster abre con `search_path=roster` (`conSearchPath`), igual que lo fijará `core` por rol. Sin eso `Crear` y `Modificar` no resuelven `outbox`. Ojo: `cmd/api` no cablea `Verificador`, así que hoy no monta las rutas de negocio (`POST /api/v1/unidades` da 404); el arreglo se prueba contra Postgres con el servicio de roster sobre ese pool.
- **Nota de código:** `cambiada_en` con reloj adelantado queda sin tope (`shortcut:` en `siguienteCambio`). El relay compartido de platform-go descarta el error de `barrer` sin log; es preexistente y no se toca aquí.
- **Despliegue, léase antes de subir este pin en `pf-svc-core`:**
  - `core` necesita `{"op_roster", "roster"}` en `searchPathPorRol` de `cmd/migrate` ANTES de subir este pin (PR aparte de `core`, en marcha). Sin eso `crearUnidad` y `modificarUnidad` devuelven error.
  - `roster.outbox` crece N filas por arranque de cualquier instancia (una por unidad), sin retención: nadie borra las filas `publicado = true` (`op_roster` no tiene `DELETE`). Queda como deuda técnica, no se resuelve aquí.
  - Las unidades insertadas por SQL fuera de la API (semillas de demo y del gate: `scripts/demo/semilla*.sql`, `scripts/gate-g2/gate.sh`) o por una réplica con código viejo no emiten evento hasta el siguiente arranque. Siémbralas ANTES de arrancar o reiniciar `operacion`.
  - Este repo sigue en `platform-go v0.1.9`: ahí `migrate.Aplicar` ejecuta cada `.sql` como un `Exec` propio, y 0002 (`REVOKE ALL`) deja a `op_roster` sin grants sobre `roster.outbox` hasta que corre 0005. Es seguro porque en `core` `cmd/migrate` corre antes de que arranque el servicio, sin tráfico que escriba en el outbox; el relay y el worker reintentan. Con tráfico vivo sería una ventana de errores. En v0.1.13 cada módulo va en una transacción y la ventana se cierra, pero toma `ACCESS EXCLUSIVE` sobre `roster.unidad` por el `ADD COLUMN` hasta el commit del módulo.
- Pruebas contra Postgres: crear, cambiar vehículo, desactivar y reactivar publican; custodios y cliente no; `cambiada_en` crece aun con reloj fijo o atrasado; republicación idempotente y con `cambiada_en` original; fallo del outbox revierte el cambio; relay y republicación hasta el bus; `migrate.Aplicar` dos veces conserva grants y datos.

**Archivos modificados:** `cmd/api/{main,main_test}.go`, `internal/roster/cambiada_concurrencia_integration_test.go`, `go.mod`, `go.sum`, `operacion.go`, `internal/roster/{servicio,armado,cambiada}.go`, `internal/roster/cambiada_integration_test.go`, `migrations/roster/0005_unidad_cambiada.sql`, `migrations/roster_cambiada_integration_test.go`, `relay_roster_integration_test.go`, `consultas_integration_test.go`, `CHANGELOG.md`.

## 2026-11-30 15:00 — `operacion`: reasignar con la guarda de asignar y cancelar libera la reserva (DEC-157 #1 y #3)

**Para quién:** quien mantiene `bff`, `core` y el panel interno. Sin ola de contrato ni GRANT nuevo: no hay evento nuevo (la cancelación sigue emitiendo `viaje.estado_cambiado`).

**Cambios:**
- **Reasignar (DEC-157 #1):** `PATCH /api/v1/viajes/{id}/asignacion` exige la misma facultad `asignarRecursos` que asignar: `jefe_operativo` y `administrador`; `monitorista`, `supervisor`, `coordinador` y el resto de los internos reciben `403`. El alcance va primero (`404` fuera de alcance). No existe fachada de reasignar en `ConsultasAPI`.
- **Liberar la reserva al cancelar (DEC-157 #3):** cancelar un viaje `ASIGNADO` o `APTO_PARA_SALIDA` (cliente u Operación) corre la transición en una tx del rol `op_asignacion` (`asignacion.Servicio.ConLiberacion`), que ya escribe en `viajes` por la excepción de ADR 31/35. En esa misma tx marca `liberada_en`, borra las filas de `asignacion.reserva_recurso` y escribe `historia_asignacion` con `accion='liberar'` y el motivo. Todo o nada. Desde `APROBADO` no hay reserva y el camino no cambia; un viaje sin asignación vigente solo transiciona. Sin GRANT nuevo: `op_viajes` sigue sin tocar `asignacion` (ADR 39 no se invoca).
- Pruebas contra Postgres: reasignar rol × alcance; cancelar libera la unidad (otro viaje la asigna justo después) por cliente y Operación desde las dos aristas; atomicidad con falla inyectada.

**Archivos:** `operacion.go`, `internal/viajes/{servicio,transicion}.go`, `internal/asignacion/servicio.go`, `guardas_reasignar_liberar_integration_test.go`, `internal/asignacion/servicio_integration_test.go`, `CHANGELOG.md`.

## 2026-11-30 12:00 — `operacion`: asignar solo del Jefe Operativo y Administrador; Operación cancela en nombre del cliente (DEC-060 #1, DEC-156)

**Para quién:** quien mantiene `bff`, `core` y el panel interno. Sin ola de contrato: `viaje.estados.yaml` no se lee en tiempo de ejecución y no cambian los tipos. Mismas reglas por HTTP y en proceso.

**Cambios:**
- **Asignar (DEC-060 #1):** `asignarRecursos` (`POST /api/v1/viajes/{id}/asignacion` y `ConsultasAPI.AsignarRecursos`) pasa por una sola guarda, `Module.asignar`, con la facultad nueva `asignarRecursos` = `jefe_operativo` y `administrador`. `monitorista`, `supervisor`, `coordinador` y el cliente reciben `403`; `ejecutivo`, `reaccion` y `cotizacion` ya recibían `403` del alcance. Orden: alcance primero, rol después (como `completarFechaHora`): un monitorista con un viaje ajeno sigue recibiendo `404`, no `403`. Antes solo se exigía el alcance.
- **Cancelar (DEC-156 #1 a #3):** `CANCELADO_POR_CLIENTE` desde `APROBADO`, `ASIGNADO` o `APTO_PARA_SALIDA` por un actor interno exige rol `jefe_operativo` o `administrador` (`403` para los demás) y motivo no vacío (`400`). Antes lo aceptaba cualquier interno con alcance y sin motivo. El camino del cliente no cambia. La marca `cancelacion_con_penalizacion` no se recalcula: sigue saliendo de `nacio_de_solicitud` (DEC-148 #14 y #27).
- **Actor en la historia:** migración `viajes/0009` agrega `transicion_viaje.actor_id` (nullable, sin backfill). `Transicionar` recibe el sujeto del token y lo guarda en toda transición. Antes la historia no registraba a nadie, ni al cliente ni al interno.
- Pruebas: rol × acción por HTTP y fachada para asignar y cancelar, con la penalización por origen y el actor. Las pruebas que cancelaban como interno sin motivo ahora llevan motivo.
- **No incluido aquí:** reasignar y liberar la reserva se hacen en la entrada siguiente (DEC-157 #1 y #3).

**Archivos:** `facultades.go`, `operacion.go`, `internal/viajes/transicion.go`, `migrations/viajes/0009_transicion_actor.sql`, `guardas_asignar_cancelar_integration_test.go`, `consultas_integration_test.go`, `internal/viajes/*_test.go`, `CHANGELOG.md`.

## 2026-11-25 13:06 — `viajes`: histórico de solo lectura para el Jefe Operativo (DEC-152 #6 y #9)

**Para quién:** el Jefe Operativo y el equipo de monitoreo del panel interno. Las reglas son las mismas por HTTP y en proceso.

**Cambios:**
- El Jefe Operativo conserva la lectura de ficha, bitácora, estadías e incidencias. Recibe `403` al fijar ETA, registrar notas de bitácora, abrir o cerrar estadías y hacer avanzar el viaje. Conserva marcar `APTO_PARA_SALIDA` y cerrar, como establece DEC-149 #7 y #8.
- `completarFechaHora` conserva sus roles de Jefe Operativo y Administrador (DEC-152 #8). Ahora rechaza con `400` una fecha anterior o igual al instante de guardar (DEC-148 #66). Conserva el `409` para viajes terminales.
- La fecha se valida con la precisión de microsegundos que guarda PostgreSQL. Las pruebas cubren ese límite, una zona horaria distinta y la precedencia del `409` terminal sobre el `400` de fecha, por HTTP y en proceso. Falta alinear el contrato.

**Archivos:** `facultades.go`, `operacion.go`, `internal/viajes/{transicion,servicio,servicio_integration_test}.go`, `consultas_integration_test.go`, `CHANGELOG.md`.

## 2026-11-25 10:00 — `solicitudes`: el jefe operativo no ve el motivo de `pago_revertido` (DEC-148 #73, revisión de #111)

**Para quién:** quien mantiene `operacion`, `bff` y el panel interno. Sin ola de contrato.

**Cambios:**
- **#73, histórico:** para quien no `veComercial` (el `jefe_operativo`), la entrada `pago_revertido` sale con `motivo` nulo (lo escribe el administrador y puede nombrar montos o referencias). El `motivo` de `reprogramada` se muestra. `recotizada`, `pago_confirmado` y `pago_revertido` siguen apareciendo, sin monto, notas, referencia ni objeto `cotizacion`. Cubre `Historico` y `ListarHistoricoSolicitud` (misma fachada). `cotizacion`, `administrador` y el cliente conservan lo que veían; el cliente no tiene histórico (403) y solo ve `motivo_rechazo`. Ningún otro camino del jefe reproduce ese motivo: el detalle, el listado y las respuestas de aprobar y rechazar no leen la tabla de transiciones salvo `motivo_rechazo` (solo en `RECHAZADO_POR_AI27`, escrito por el propio jefe); los avisos y los errores no incluyen motivos.
- Aclaración: para el jefe, `cotizacion: null` y `pago: null` significan **oculto**, no "sin cotizar" (el contrato dice "null mientras no se ha cotizado"; una solicitud `PAGADO` siempre tiene ambos). Comentarios de `armar`, `Historico` y `ConsultasAPI`.
- Pruebas: la tabla rol × campo cubre el motivo de `pago_revertido` (con un monto y una referencia) y el de `reprogramada`; el cliente ve el motivo como antes; el 404/409 de permiso y estado de `Aprobar` gana a `fecha_hora_servicio_pasada`; lista de permitidos de `veComercial`. Las pruebas del histórico ya no fallan por `nil pointer`, sino por aserción.
- **Pendiente para la próxima ola de contrato (no se tocó el contrato):** documentar `fecha_hora_servicio_pasada` en `aprobarSolicitud` (`operacion.yaml`, `bff.yaml`), el 409 de `confirmarPago` por un segundo pago tardío (`transicion_no_permitida`) y la nota del `null` del jefe.

**Archivos:** `internal/solicitudes/{historico,servicio}.go`, `operacion.go` (comentarios), `internal/solicitudes/seguimiento_test.go`, `consultas_solicitudes_integration_test.go`, `CHANGELOG.md`.

## 2026-11-24 20:00 — `solicitudes`: el jefe operativo sin lo comercial, aprobar con fecha pasada y `viaje_id` en la auditoría de `aprobada` (DEC-148 #67 a #71)

**Para quién:** quien mantiene `operacion`, `bff` y los frontends. Sin ola de contrato: `cotizacion` y `pago` ya son opcionales (nulos) en tracer.45.

**Cambios:**
- **#67, el jefe operativo no ve nada comercial:** para ese rol, `cotizacion` y `pago` salen `null` en el detalle, el listado, las respuestas de aprobar y rechazar y los métodos de `ConsultasAPI` (misma fachada). La consulta tampoco lee monto, moneda, notas ni `pago_solicitud` para él. En el histórico conserva todas las acciones, estados y actores, pero ningún objeto `cotizacion` ni el `motivo` de `pago_revertido` (ver el seguimiento de abajo) (la lectura de versiones solo trae versión, entrega, vigencia y actor). `cotizacion`, `administrador` y el cliente conservan lo que ya veían. `Actor.veComercial` es una lista de permitidos.
- **#68, aprobar con la fecha del servicio pasada:** `Aprobar` responde 409 `fecha_hora_servicio_pasada` si esa fecha no es posterior al instante actual del reloj (igual al instante actual también se rechaza, como `exigeFutura`); la solicitud no cambia. El contrato tracer.45 no documenta ese código (ver PR).
- **#70, auditoría de `aprobada` ligada al viaje:** su fila lleva `viaje_id` (el id de la solicitud) y se escribe después de crear el viaje, dentro del interceptor y de la misma transacción (`Cambio.Tras`). Las demás acciones siguen con `viaje_id` nulo y el id en `detalle`. No hay FK en `registro_auditoria.viaje_id`; el orden lo fija una prueba con un trigger.
- #69 y #71 solo confirman lo implementado: se quitó el `TODO(producto)` de `cotizacion_nueva` y se citan las decisiones en los comentarios.
- Pruebas: tabla rol × campo comercial en detalle, listado e histórico; la consulta del jefe no lee lo comercial (con control); aprobar y rechazar del jefe; aprobar en el límite (un segundo antes, mismo instante, un segundo después, en UTC y en Ciudad de México); `viaje_id` solo en `aprobada` y después del viaje; tabla equivalente por `ConsultasAPI`. `TestAprobarCreaElViaje` ahora exige `viaje_id` en lugar de nulo.

**Archivos:** `internal/solicitudes/{servicio,lectura,historico,aprobar,maquina}.go`, `internal/solicitudes/{aprobar_test,seguimiento_test}.go` (nuevo el segundo), `consultas_solicitudes_integration_test.go`, `CHANGELOG.md`.

## 2026-11-24 18:00 — `solicitudes`: auditoría de cada acción, histórico unificado y los 12 métodos de `ConsultasAPI` (E10-T11, DEC-148 #42)

**Para quién:** quien mantiene `operacion`, `bff` y `pf-svc-core`. Ruta nueva `GET /api/v1/solicitudes/{id}/historico`; `ConsultasAPI` gana 12 métodos (firmas de `COSTURAS.md` §2); migración `solicitudes/0007_creado_por.sql`.

**Cambios:**
- **Auditoría** (`auditoria.registro_auditoria`, módulo `solicitudes`, misma transacción que la acción, con el interceptor): `creada`, `recotizada`, `reprogramada` y `fecha_cambiada_en_cotizacion` (cuando la cotización cambia la fecha del cliente o de la versión anterior, con fecha anterior y nueva) se suman a las transiciones, que ya audita `transicionar`. Si la auditoría falla, la acción revierte entera. Sin datos comerciales en el detalle. `viaje_id` queda NULL.
- `0007_creado_por.sql`: `solicitud.creado_por` (el `sub` de quien creó) para que el histórico tenga el actor de `creada`; `op_solicitudes` no lee `auditoria`. Sin `GRANT` nuevo: la columna no es actualizable. La `0006` es de #106.
- `historico.go`: `Historico` une la solicitud, `transicion_solicitud`, las versiones de la cotización y las reprogramaciones en orden cronológico (empates: creada, transición, recotizada, reprogramada). La primera cotización va en `cotizada`; las siguientes, en `recotizada`, con la versión completa. Solo `cotizacion`, `administrador` y el jefe operativo en `PAGADO`; el cliente y los demás, 403; solicitud inexistente o que el jefe ya no ve, 404. Se conserva tras aprobarse. Un `sub` que no sea UUID sale como `actor_id` null (el contrato lo tipa como `Id`).
- `operacion.go`, `solicitudes.go`, `facultades.go`: los 12 métodos de `ConsultasAPI` (`CrearSolicitud`, `ListarSolicitudes`, `ObtenerSolicitud`, `ListarHistoricoSolicitud`, `CotizarSolicitud`, `ReprogramarSolicitud`, `RechazarCotizacion`, `CancelarSolicitud`, `ConfirmarPago`, `RevertirPago`, `AprobarSolicitud`, `RechazarSolicitud`) sobre la misma fachada que las rutas (I3); 503 si falta el pool de `op_solicitudes`.
- Pruebas: una fila de auditoría por acción en orden y con actor; falla de auditoría revierte cada acción (siete); inmutabilidad por permisos (histórico, cotizaciones, reprogramaciones, auditoría y viajes); histórico completo y su consistencia con la auditoría; el ciclo completo por los 12 métodos de la fachada.

## 2026-11-24 15:00 — `solicitudes`: permisos por rol, listado, detalle y avisos (E10-T9, E10-T10, DEC-148 #20, #22, #53 a #57)

**Para quién:** quien mantiene `operacion`, `bff` y los frontends. Rutas nuevas `GET /api/v1/solicitudes` y `GET /api/v1/solicitudes/{id}`.

**Cambios:**
- `lectura.go`: `Listar` y `Obtener`. Cliente: las de su organización. `cotizacion` y `administrador`: todas, en cualquier estado. `jefe_operativo`: exactamente las `PAGADO` (su bandeja). Monitorista, supervisor, coordinador, ejecutivo y reacción: `403` en el listado y por id, decidido por el rol antes de tocar la base. Lo que el actor no ve (otra organización; el jefe fuera de `PAGADO`) responde `404`, igual que lo que no existe. Orden de la más nueva a la más antigua, páginas de 50, cursor keyset `(creado_en, id)`, `estado` filtra (400 si no existe).
- Avisos derivados del estado y la hora, no almacenados: `nueva` (SOLICITADO, a `cotizacion` y `administrador`), `por_vencer` (COTIZADO, desde las 00:00 de `America/Mexico_City` del último día − 3, a `cotizacion`, `administrador` y cliente), `cancelacion_con_penalizacion` (a `cotizacion`/`administrador`), `cotizacion_nueva` y `rechazo_de_ai27` (al cliente). Nada para el jefe operativo; nada por pago ni aprobación (#56).
- `Actor.puedeVer` es la regla única de visibilidad; `aprobar.go` la usa en lugar de su guarda propia.
- `armar` es método de `Servicio` (recibe al actor para los avisos) y tolera un rechazo sin fila de histórico.
- `facultades.go` y `solicitudes.go`: `listarSolicitudes` y `obtenerSolicitud`.
- Pruebas: alcance por rol en listado y por id, paginación con empates, fronteras de "por vencer" con reloj, avisos por rol, misma fila antes y después de aprobar, cotización vigente, y la tabla rol × acción completa (9 roles × 11 acciones) por HTTP.
- **Pendiente de este tramo:** los 12 métodos nuevos de `ConsultasAPI` y el histórico (`ListarHistoricoSolicitud`) llegan con E10-T11.

## 2026-11-24 13:00 — `solicitudes`: pruebas de la forma de `viaje.*` y del `search_path` al aprobar (revisión de #108)

**Para quién:** quien mantiene `operacion`, `reportes` y `mensajeria`. Sin cambio de comportamiento.

**Cambios:**
- `aprobar_test.go`: `TestAprobarPublicaLaFormaDeViajesCrear` fija clave por clave el payload, `Version`, `agregado_id` y `ocurrido_en` de `viaje.creado` y `viaje.mensajeria_habilitada` con valores escritos a mano, los mismos que emite `viajes.Crear` (`reportes` lee `creado_en`; `mensajeria`, `viaje_id` y `cliente_id`). `TestPublicarEnViajesRestauraElSearchPath` afirma que un evento publicado después en la misma transacción va a `solicitudes.outbox` y no a `viajes.outbox`.
- `aprobar.go`: solo comentarios. `TODO(producto)` de aprobar con la fecha del servicio ya pasada (DEC-148 #66 no lo cubre), `TODO(arquitectura)` del bloqueo antes de la guarda de visibilidad, y la fragilidad del `search_path` apuntando a su prueba.

## 2026-11-24 12:00 — `solicitudes`: aprobar y rechazar, con el viaje creado en la misma transacción (E10-T8, ADR 39, DEC-148 #3, #52, #58)

**Para quién:** quien mantiene `operacion`, `bff` y `pf-svc-core`. Cambia comportamiento: rutas nuevas `POST /api/v1/solicitudes/{id}/aprobacion` y `/rechazo`; toda transición de la solicitud queda auditada.

**Cambios:**
- `aprobar.go`: `Aprobar` pasa `PAGADO → APROBADO` y, en la MISMA transacción, inserta el viaje en `APROBADO` con el id de la solicitud (`nacio_de_solicitud = true`, tracto copiado), sus destinos en `viajes.destino` y `viaje.creado` + `viaje.mensajeria_habilitada` en `viajes.outbox` (ADR 35; misma forma que `viajes.Crear`). Con el pool de `op_solicitudes`, que tiene `search_path=solicitudes`: el publicador de la plataforma resuelve `outbox` por `search_path`, así que se apunta a `viajes` solo dentro de la transacción (`set_config` local) y se restaura.
- **GRANT:** no hizo falta `SELECT` en `viajes.viaje` (el `INSERT` sin `RETURNING` ni `ON CONFLICT` no lo pide) ni `INSERT` en `viajes.transicion_viaje` (el viaje que crea Operación tampoco la escribe, DEC-148 #58). No hay migraciones nuevas. La prueba de integración lo demuestra con el rol real.
- `Rechazar`: `PAGADO → RECHAZADO_POR_AI27`, motivo obligatorio, sin marca ni viaje; `Solicitud.motivo_rechazo` ya se llena (el cliente lo ve, #55).
- Guardas: el jefe operativo no ve fuera de `PAGADO` (404, también en la carrera perdida); el administrador recibe `409 transicion_no_permitida`; sin fecha y hora, `409 fecha_hora_servicio_requerida`.
- `maquina.go`: `transicionar` escribe ahora la auditoría (`auditoria.registro_auditoria`, módulo `solicitudes`) con el interceptor, en la misma transacción. `viaje_id` queda en NULL y el id de la solicitud va en `detalle`: el expediente del viaje no debe mostrar acciones comerciales de la etapa de cotización. Sin datos comerciales en el detalle.
- `facultades.go` y `solicitudes.go`: facultad `jefe_operativo` y `administrador` y las dos rutas.
- Pruebas: viaje, destinos, eventos y auditoría con valores a mano; guardas por estado y rol; atomicidad con falla inyectada en seis puntos (incluido el commit); carreras aprobar/aprobar, aprobar/rechazar y aprobar/cancelar; facultad por rol por HTTP.

## 2026-11-24 12:00 — `solicitudes`: el vencimiento ya no cierra una solicitud recién recotizada (E10-T7, revisión de #107)

**Para quién:** quien mantiene `operacion`. Corrige un defecto: una solicitud recotizada justo cuando el worker la tomaba podía quedar `VENCIDA` con una cotización vigente recién entregada (recuperable por la vía de `VENCIDA → PAGADO`, #64).

**Cambios:**
- `vencimiento.go`: `vencer` repite la condición (estado `COTIZADO` y vigencia de la última versión terminada) con una consulta nueva DESPUÉS de tomar el bloqueo. La sentencia que bloquea evalúa la vigencia con la instantánea de su inicio, y una recotización sin cambio de fecha no actualiza la fila de `solicitud`, así que Postgres no la reevaluaba.
- Prueba `TestVencerNoCierraUnaSolicitudRecotizadaEnCarrera`: lanza `vencer` y `Cotizar` a la vez sobre 2400 solicitudes; sin el arreglo fallan unas 25, con él ninguna.

## 2026-11-24 09:00 — `solicitudes`: vencimiento automático de la cotización (E10-T7, DEC-148 #15, #50, #63)

**Para quién:** quien mantiene `operacion` y `pf-svc-core`. Cambia comportamiento: `COTIZADO` sin pago pasa solo a `VENCIDA`. `core` debe arrancar `Workers()` (ya lo hace para el relay) para que corra.

**Cambios:**
- `internal/solicitudes/vencimiento.go`: `VencerVencidas` y `WorkerVencimiento` (`vencimiento:solicitudes`, cada minuto, no necesita bus). Vence cuando el día de hoy en `America/Mexico_City` es posterior al último día de vigencia de la ÚLTIMA versión de la cotización (entrega + 15 días, inclusive): el último día no vence ni a las 23:59:59; a las 00:00:00 del siguiente, sí. Disparador `sistema`, sin actor, sin marca, sin viaje.
- **Una sola ejecución con varias réplicas:** cada solicitud se cierra en su propia transacción con `SELECT ... FOR UPDATE OF s SKIP LOCKED` repitiendo la condición bajo el bloqueo. Se eligió esto y no un `pg_advisory_lock` global porque no serializa a las réplicas, no deja un lock colgado si una muere y se protege además de un pago en vuelo (la fila bloqueada se salta y gana el pago, #15). Una falla en una solicitud no frena al resto; la siguiente corrida reintenta.
- La reversa con la vigencia terminada regresa a `COTIZADO` y este worker la cierra en su siguiente corrida (#63). Se quita ese `TODO(producto)`.
- `maquina.go`: `transicionar` hace `UPDATE ... WHERE estado = <de>` y responde `409 transicion_no_permitida` si no afecta una fila (defensa en profundidad pedida en la revisión de #103).
- `operacion.go`: `Workers()` incluye el vencimiento cuando hay pool de `op_solicitudes`.
- Pruebas: frontera con reloj, sin marca ni viaje, pagada/recotizada/idempotencia, reversa, cuatro réplicas, pago en vuelo, falla a mitad de lote con reintento, worker y cableado en el módulo.
## 2026-11-23 19:00 — `solicitudes`: la base solo admite moneda MXN en la cotización (DEC-148 #62)

**Para quién:** quien mantiene `operacion` y quien aplica migraciones. No cambia el comportamiento del servicio, que ya validaba `MXN`. Una fila con otra moneda hará fallar la migración (no debería existir).

**Cambios:**
- `migrations/solicitudes/0006_cotizacion_moneda_mxn.sql`: `CHECK (moneda = 'MXN')` en `solicitudes.cotizacion` (constraint `cotizacion_moneda_mxn`), aditiva e idempotente. Es la única tabla con moneda. Sin cambios de GRANT. `0004` no se edita: su comentario de "moneda texto libre / catálogo pendiente" quedó superado y la nota está en `0006`.
- `internal/solicitudes/integracion_test.go`: `TestCotizacionMonedaSoloMXN` (`USD`, `mxn` y ` MXN ` fallan por el CHECK; `MXN` pasa).
- Se cierra el pendiente "catálogo de monedas" de la entrada del 2026-11-23 de `E10-T4`: no habrá catálogo.

## 2026-11-23 18:30 — `solicitudes`: el pago tardío ocurre una sola vez y la fecha de pago puede ser futura (DEC-148 #64, #65)

**Para quién:** quien mantiene `operacion`, `bff` y el panel interno. Cambia comportamiento: un segundo `VENCIDA → PAGADO` en la misma solicitud responde `409 transicion_no_permitida`.

**Cambios:**
- `pago.go`: `ConfirmarPago` consulta el histórico (`transicion_solicitud`, de `VENCIDA` a `PAGADO`) dentro de la transacción y bajo el `FOR UPDATE` de la solicitud. Se lee el histórico y no `pago_solicitud` porque es append-only, lo escribe solo `transicionar` y conserva la arista aunque el pago se revierta. El contrato (tracer.45) solo define `transicion_no_permitida` y `fecha_pago_fuera_de_vigencia` para este 409; se usó el primero. Se quita el `TODO(producto)` de la repetición; el de la reversa con vigencia terminada (#63) sigue.
- La fecha del pago futura se acepta mientras caiga en la vigencia (#65); el código ya lo permitía, ahora lo fija una prueba.
- Pruebas (`pago_test.go`): `TestPagoTardioUnaSolaVez` (segundo pago rechazado sin rastro; un pago normal revertido no consume el tardío) y `TestFechaDePagoFutura`.

## 2026-11-23 18:00 — `solicitudes`: moneda única MXN y fecha del servicio futura al cotizar y reprogramar (DEC-148 #62, #66)

**Para quién:** quien mantiene `operacion`, `bff` y los frontends. Cambia comportamiento: cotizar con otra moneda o con fecha pasada responde `400`; reprogramar a una fecha pasada responde `400`.

**Cambios:**
- `cotizacion.go`: la única moneda es `MXN`, exacta (`USD`, `mxn` o ` MXN ` se rechazan; ya no se recorta). El monto admite cero y rechaza negativos. `Cotizar` y `Reprogramar` exigen una fecha del servicio posterior al reloj (`exigeFutura`, #103). Se quita el `TODO(producto)` de moneda y monto.
- Pruebas: `cotizacion_test.go` (monedas, monto cero y negativo, fecha pasada, igual a ahora y un segundo después, también en `Reprogramar`) y `solicitudes_integration_test.go` (la fecha HTTP es relativa a hoy para no caducar).
- **Contrato:** `CotizacionEntrada.moneda` es `string` libre en tracer.45; la validación vive en `operacion`. Pasarla a enum es una ola aditiva de contrato que el Lead debe decidir (la descripción del contrato advierte que estrechar a enum es incompatible); no se hizo aquí.

## 2026-11-23 17:30 — `solicitudes`: la fecha del servicio al crear debe ser futura (DEC-148 #66)

**Para quién:** quien mantiene `operacion`, `bff` y los frontends. Cambia comportamiento: `Crear` con `fecha_hora_servicio` en el pasado responde `400`.

**Cambios:** `exigeFutura` (`servicio.go`) rechaza una fecha igual o anterior al reloj del servicio; `Crear` la aplica cuando el cliente envía fecha (es opcional). Se compara el instante, que da lo mismo medido en `America/Mexico_City` que en UTC. `TestCrear` usa un reloj fijo y cubre ayer, igual a ahora, un segundo antes, hora en CDMX y un segundo después (se acepta).

## 2026-11-23 11:30 — `solicitudes`: prueba del pago contra la última cotización (revisión de #105)

**Para quién:** quien mantiene `operacion`. No cambia comportamiento.

**Cambios:** `TestPagoSeValidaContraLaUltimaCotizacion`: tras recotizar, una fecha que solo cabe en la v1 se rechaza y una que solo cabe en la v2 se acepta y el pago apunta a la versión 2; falla si `ConfirmarPago` lee la primera versión. Las mutaciones vivas restantes del informe (`transicionar` sin el dato generado y el motivo de la reversa validado también en `RevertirPago`) quedan vivas por ser redundancias benignas.

## 2026-11-23 10:40 — solicitudes: confirmar el pago, pago tardío y reversa (E10-T6)

**Para quién:** quien mantiene `operacion`, `bff` y el panel interno. Agrega `PUT /api/v1/solicitudes/{id}/pago` y `POST /api/v1/solicitudes/{id}/reversa-pago` (OpenAPI de tracer.45). Se apila sobre E10-T4/T5 (PR #104).

**Resumen:** `cotizacion` y `administrador` confirman el pago (`COTIZADO → PAGADO`); la fecha del pago es obligatoria y debe caer entre el día de entrega de la última cotización y su último día de vigencia, ambos incluidos (`409 fecha_pago_fuera_de_vigencia`); gana la fecha del pago, no la de la confirmación. Desde `VENCIDA` solo se admite la excepción `VENCIDA → PAGADO` con el pago dentro de la vigencia, registrada como `pago_confirmado_tardio`. Solo el `administrador` revierte (`PAGADO → COTIZADO`), con motivo obligatorio; el pago queda marcado como revertido, no borrado.

**Cambios:**
- `migrations/solicitudes/0005_pago.sql` (nuevo): `pago_solicitud` con un único pago vigente por solicitud (índice único parcial); `UPDATE` solo de `revertido_en`.
- `internal/solicitudes/pago.go` (nuevo), `servicio.go`: `ConfirmarPago`, `RevertirPago`, y el pago vigente en la respuesta.
- `solicitudes.go`, `facultades.go`: rutas, fachadas y facultades (`confirmarPago`: cotizacion y administrador; `revertirPago`: administrador).
- Pruebas: `internal/solicitudes/pago_test.go`, `integracion_test.go` (privilegios), `solicitudes_integration_test.go` (HTTP por rol).

**Pendiente de producto (`TODO(producto)`):** qué pasa al revertir cuando la vigencia ya terminó (vence de inmediato o se recotiza) y si `VENCIDA → PAGADO` puede repetirse.

## 2026-11-23 11:15 — `solicitudes`: prueba de la fecha del servicio al cotizar (revisión de #104)

**Para quién:** quien mantiene `operacion`. No cambia comportamiento.

**Cambios:** `TestCotizarPersisteFechaDelServicio` lee de la base `solicitud.fecha_hora_servicio` tras cotizar y recotizar; falla si `Cotizar` deja de actualizarla (E10-T8 la lee para la guarda de DEC-010 #2 y para el viaje).

## 2026-11-23 10:37 — solicitudes: cotizar, recotizar, reprogramar, rechazar la cotización y cancelar (E10-T4, E10-T5)

**Para quién:** quien mantiene `operacion`, `bff` y el panel/portal. Agrega cuatro rutas del OpenAPI de tracer.45: `PUT /api/v1/solicitudes/{id}/cotizacion`, `PUT .../fecha-hora`, `POST .../rechazo-cotizacion` y `POST .../cancelacion`. Se apila sobre E10-T2/T3 (PR #103).

**Resumen:** `cotizacion` y `administrador` cotizan (`SOLICITADO → COTIZADO`), recotizan (versión nueva, sin cambio de estado, vigencia desde la última entrega) y reprograman una solicitud `PAGADO` con motivo obligatorio. El cliente dueño rechaza la cotización (`COTIZADO → RECHAZADO_POR_CLIENTE`) o cancela (`CANCELADO_POR_CLIENTE`, con marca de penalización solo desde `PAGADO`); una solicitud de otra organización responde 404. La vigencia (15 días, `America/Mexico_City`) se calcula al entregar la cotización para guardar `vigente_hasta`; el vencimiento automático no entra (E10-T7).

**Cambios:**
- `migrations/solicitudes/0004_cotizacion.sql` (nuevo): `cotizacion` (una fila por versión, solo `INSERT`) y `reprogramacion_solicitud` (solo `INSERT`).
- `internal/solicitudes/cotizacion.go`, `respuesta.go` (nuevos), `servicio.go`: `Cotizar`, `Reprogramar`, `RechazarCotizacion`, `Cancelar` y la cotización vigente en la respuesta.
- `solicitudes.go`, `facultades.go`: rutas, fachadas y facultades por rol.
- Pruebas: `internal/solicitudes/cotizacion_test.go`, `respuesta_test.go`; `solicitudes_integration_test.go` (HTTP por rol).

**Pendiente de producto (`TODO(producto)` en el código):** catálogo de monedas y límites del monto; cómputo exacto del último día de vigencia.

## 2026-11-23 12:00 — `solicitudes`: pruebas del informe de revisión de #103 (concurrencia, metadatos de aristas, relay) y comentarios al día

**Para quién:** quien mantiene `operacion`. No cambia comportamiento: cierra los hallazgos de pruebas y comentarios del informe `semantic-review/2026-11-21-pr-103-105-operacion-solicitudes.md`.

**Cambios:**
- `TestCarreraCancelarVsPagarSerializa`: 40 carreras cancelar vs pagar sobre la misma solicitud; falla si `cargar` pierde `FOR UPDATE` (verificado con la mutación).
- `TestMetadatosDeAristasADR38`: disparador, acción, guarda de motivo y marca de las 11 aristas con valores escritos a mano desde el ADR 38 y el OpenAPI, independientes de `aristas`.
- `TestRelayDeSolicitudesEntregaAlBus`: `solicitud.creada` llega al bus por `outbox-relay:solicitudes` con el pool `op_solicitudes`.
- Comentarios: ya no dicen que el outbox de `viajes` es el único de `operacion` (`operacion.go`, `internal/asignacion/doc.go`); el comentario DEC-060 #2 de `facultades.go` vuelve a `guardarFicha`.

## 2026-11-23 10:34 — módulo `solicitudes`: máquina de estados y crear la solicitud (E10-T2, E10-T3; ADR 38, DEC-148)

**Para quién:** quien mantiene `operacion`, `bff` y `pf-svc-core`. Agrega la ruta `POST /api/v1/solicitudes` (solo el cliente) y el pool opcional `Pools.Solicitudes`; sin ese pool no se monta nada y el resto del servicio no cambia. `core` debe pasar el pool de `op_solicitudes` con `search_path=solicitudes` (no se toca `pf-svc-core` aquí).

**Resumen:** `solicitudes` es el único dueño de las transiciones de la solicitud: una sola función (`transicionar`) valida contra `estados.PuedeTransicionarSolicitud` (tracer.45), el disparador de la arista y la guarda de motivo, y escribe el estado, su fila en `transicion_solicitud` y el evento `solicitud.estado_cambiado` en la misma transacción. Crear la solicitud nace en `SOLICITADO` con la organización del token y publica `solicitud.creada` por el outbox del esquema `solicitudes` (payload generado del contrato, sin datos comerciales ni marca de penalización).

**Cambios:**
- `migrations/solicitudes/0003_solicitud.sql` (nuevo): tablas `solicitud` (CHECK del enum de estados y de la marca de penalización), `transicion_solicitud` (solo `INSERT`) y `outbox`; `GRANT` mínimos de `op_solicitudes` (`UPDATE` solo de `estado`, `marca_penalizacion` y `fecha_hora_servicio`).
- `internal/solicitudes/` (nuevo): `maquina.go` (aristas del ADR 38, `transicionar`, publicación de eventos), `servicio.go` (`Crear`, carga con bloqueo), `doc.go`.
- `solicitudes.go`, `operacion.go`, `facultades.go` (nuevo/editados): `Pools.Solicitudes`, relay `outbox-relay:solicitudes`, ruta y facultad `crearSolicitud` (solo `cliente`).
- Pruebas: `internal/solicitudes/maquina_test.go`, `integracion_test.go` (los 64 pares de estados contra Postgres, rechazos, atomicidad con falla inyectada, CHECK, privilegios, creación); `solicitudes_integration_test.go` (HTTP por rol); `consultas_integration_test.go` (el módulo de prueba pasa el pool).
- `go.mod`: `google.golang.org/protobuf` pasa de indirecta a directa (serializa los eventos).

**Pendiente (otras historias):** las demás acciones (E10-T4 a T6), vencimiento, aprobación, permisos por rol sobre lectura, bandejas, avisos (`avisos` sale vacío) y auditoría histórica (E10-T7 a T11); los métodos de `ConsultasAPI`; el cableado en `pf-svc-core`.

## 2026-11-20 14:50 — esquema `solicitudes`, rol `op_solicitudes` y su excepción de GRANT (E10-T1, ADR 39)

**Para quién:** quien mantiene `operacion` y `pf-svc-core`. No cambia ninguna API: deja listo el esquema donde vivirá el módulo de solicitudes (E10-T2 en adelante) y los privilegios con los que su aprobación creará el viaje en la misma transacción.

**Resumen:** `operacion` pasa a seis esquemas. `op_solicitudes` es dueño de `solicitudes` y es la segunda excepción de GRANT cruzado del sistema: solo `INSERT` en `viajes.viaje`, `viajes.destino`, `viajes.outbox` y `auditoria.registro_auditoria`. Nada de `UPDATE`, `DELETE` ni `SELECT` en `viajes`, y nada sobre `bitacora`, `asignacion`, `roster` ni `catalogos`. El esquema queda sin tablas: el modelo de la solicitud es de E10-T2.

**Cambios:**
- `migrations/solicitudes/0001_init.sql`, `0002_grants.sql` (nuevos): esquema, rol y partir de cero con `REVOKE`, igual que `viajes/0002_grants.sql`.
- `migrations/viajes/0008_grants_op_solicitudes.sql`, `migrations/auditoria/0003_grants_op_solicitudes.sql` (nuevos): el tramo de la excepción, otorgado desde el esquema destino, en la fase de grants.
- `migrations/migrations.go`: `solicitudes` en el embed, en `Orden` (al final) y en `RolPorEsquema`; `core/cmd/migrate` lo recoge solo.
- `migrations/grants_integration_test.go`: la prueba aplica todas las migraciones (antes solo `0001` y `0002`) y agrega `op_solicitudes`: lo que sí puede y cada negación contra Postgres real, y que ningún otro rol ni `PUBLIC` tiene privilegios sobre `solicitudes`.
- Revisión del PR #101: las negaciones de `op_solicitudes` se guían por la tabla `permisosOpSolicitudes` (una por tabla de `viajes` y `auditoria`, con SELECT, INSERT, UPDATE y DELETE contra Postgres) y se comprueba que no tenga `CREATE` sobre `viajes` ni `auditoria`; una tabla nueva sin permiso declarado falla la prueba. Los grants no cambian. Enmienda del ADR 39 (DEC-148 #58): `op_solicitudes` recibe `INSERT` en `viajes.destino` (lo que escribe `Crear`) y pierde `transicion_viaje` y su secuencia; se concede solo si E10-T8 la necesita. La migración `0008` se corrigió en su lugar: no estaba en `pf-op-d`/`-q`/`-m`.
- `internal/viajes/servicio_integration_test.go`, `consultas_integration_test.go`: pre-crean `op_solicitudes` cuando aplican solo las migraciones de `viajes`.
- Comentarios que decían "única excepción de GRANT cruzado": `migrations/viajes/0002_grants.sql`, `0004_incidencia_estadia.sql`, `migrations/asignacion/0001_init.sql`, `migrations/auditoria/0001_init.sql`, `internal/asignacion/{doc,servicio}.go`, `internal/descargas/servicio.go`, `operacion.go`, `README.md`.

## 2026-11-20 14:10 — el viaje de V2: nace en APROBADO y la solicitud sale del viaje (tracer.45, ADR 38)

**Para quién:** el panel interno y el portal del cliente (vía `bff` y `pf-svc-core`). Para quien mantiene el servicio: el viaje pierde cuatro estados, el cliente deja de crear viajes y se borra la regla de alcance que filtraba por haber pasado por `APROBADO`.

**Resumen:** sube el pin a `v0.1.0-tracer.45`. El viaje siempre nace en `APROBADO` y solo lo crea Operación (`jefe_operativo`, `administrador`); el cliente recibe `403`. El cliente solo puede llevar su viaje a `CANCELADO_POR_CLIENTE` (ya no rechaza la escolta, DEC-148 #14). `Viaje.cancelacion_con_penalizacion` sale de la nueva columna `nacio_de_solicitud` (DEC-148 #14, #27); en esta ola ningún camino la pone en `true`, la pondrá la aprobación de la solicitud (E10-T8).

**Cambios:**
- `go.mod`, `go.sum`: pin a `v0.1.0-tracer.45`. Retirados `SOLICITADO`, `RECHAZADO_POR_AI27`, `RECHAZADO_POR_CLIENTE` y `CANCELADO` (renombrado a `CANCELADO_POR_CLIENTE`).
- `migrations/viajes/0007_estados_v2.sql` (nuevo, idempotente): reemplaza el `CHECK estado_token_valido` por los 10 estados solo si su definición difiere (no lo suelta en cada arranque) y agrega `nacio_de_solicitud boolean NOT NULL`, sin `DEFAULT` tras rellenar las filas existentes: quien inserte un viaje sin decidir la columna falla. No migra datos: si hay filas con un estado retirado, aborta con un mensaje que nombra cada estado y su conteo (sin `NOT VALID`).
- `internal/viajes/transicion.go`: el cliente solo va a `CANCELADO_POR_CLIENTE`; se eliminan las guardas de `SOLICITADO → APROBADO` y `→ RECHAZADO_POR_AI27` (y `datosGuarda`). Devuelve `cancelacion_con_penalizacion`.
- `internal/descargas/servicio.go`: `leerViaje` devuelve `cancelacion_con_penalizacion` como las otras rutas.
- `internal/viajes/servicio.go`: `Crear` solo para `jefe_operativo` y `administrador` (`roles.Rol*`; otro rol, `403`), siempre en `APROBADO` y con `nacio_de_solicitud = false` explícito; pierde el parámetro `tenant`. Lectura, lista y detalle devuelven `cancelacion_con_penalizacion`. Se elimina la consulta de `SOLICITADO → CANCELADO` de `HechosAlcance`.
- `internal/alcance/regla.go`: se borran `PasoPorAprobado`, `SQLPasoPorAprobado` y `CanceladoDesdeSolicitado`; `Hechos` queda con `ClienteID`. El monitoreo ve los viajes de sus clientes sin más filtro.
- `operacion.go`, `facultades.go`, `internal/asignacion/servicio.go`: comentarios y la llamada a `Crear`.
- Pruebas: `internal/alcance/regla_test.go` (se borra `TestPasoPorAprobado`), `internal/viajes/*_integration_test.go`, `alcance_integration_test.go`, `consultas_integration_test.go`, `internal/asignacion/servicio_integration_test.go`, `migrations/grants_integration_test.go` reescritas sin los estados retirados; casos nuevos: el cliente no crea (403), no rechaza la escolta (403) y la marca de penalización en crear, obtener, listar, transicionar y descargar; 403 de `Crear` para cada rol sin facultad y el positivo de `administrador`; el CHECK de `viaje.estado` coincide con `estados.EstadosViaje`; la columna no tiene `DEFAULT`; la `0007` aborta con estados retirados y se reaplica sin error.

## 2026-11-18 12:15 — la proyección de alcance se indexa por `idp_subject` (tracer.42, DEC-149 #22)

**Para quién:** el Monitorista, el Supervisor y el Coordinador, que con un IdP real no veían ningún viaje: el token trae el `sub` opaco del IdP y la proyección se indexaba por `sujeto_id` (DEC-072).

**Cambios:**
- `go.mod`/`go.sum`: `api-client-go` a `v0.1.0-tracer.42`. Sin constantes renombradas.
- `migrations/viajes/0006_alcance.sql`: la llave de `viajes.alcance_sujeto` es `idp_subject` (la migración todavía no estaba en `-d`).
- `internal/alcance`: el consumidor lee `idp_subject` de `alcance.cambiado` y rechaza un payload sin él; el reconstructor lo toma de `listarAlcances`.
- `facultades.go`: la guarda busca el alcance por `claims.Subject` sin atajo.

## 2026-11-17 16:25 — Alcance del monitoreo por cliente y cliente de la unidad (tracer.41, DEC-149)

**Para quién:** el panel interno (vía `bff` y `pf-svc-core`). El Monitorista, el Supervisor y el Coordinador dejan de ver todos los viajes: ven solo los de sus clientes efectivos ("mis clientes" en `identidad`) que pasaron por `APROBADO`. El Jefe Operativo arma la unidad con el cliente al que sirve. Para quien mantiene el servicio: una proyección nueva en Postgres, un consumidor durable con reconstrucción al arrancar, una tercera operación en la arista restringida a `identidad` y una guarda única de alcance para todas las rutas de viaje.

**Resumen:** sube el pin a `v0.1.0-tracer.41` (sin constantes renombradas). Aplica la regla de alcance de `operacion.yaml` en `listarViajes`, `obtenerViaje` y todos sus subrecursos, proyecta `alcance.cambiado` y agrega `cliente_id` a la unidad del roster.

**Comportamiento:**
- `listarViajes`: `jefe_operativo` y `administrador`, todos; `monitorista`, `supervisor` y `coordinador`, los viajes cuyo `cliente_id` está en sus clientes efectivos y que pasaron por `APROBADO` (nunca `SOLICITADO`, `RECHAZADO_POR_AI27` ni un viaje cancelado desde `SOLICITADO`). El filtro va en la consulta, antes del cursor. `ejecutivo` y `reaccion`, `403`. El Cliente, sin cambio.
- `obtenerViaje` y toda ruta `/api/v1/viajes/{id}/...` (ficha, transiciones, ETA, fecha-hora, estadías, incidencias, bitácora, asignación, adjuntos, descargas) y los métodos equivalentes de la fachada: fuera de alcance `404`, antes de cualquier efecto. `ejecutivo`, `403`. `reaccion` lee `obtenerViaje` y `obtenerAsignacion` sin filtro (el `bff` compone su caso de emergencia) y recibe `403` en lo demás. `403` sigue siendo para la acción que el rol no tiene.
- En un préstamo decide el cliente del viaje, no el de la unidad (DEC-149 #5). Un sujeto sin alcance proyectado no ve ningún viaje (falla cerrado).
- `ASIGNADO → APTO_PARA_SALIDA`: ya lo ejecutaban el jefe y el monitoreo; queda probado (DEC-149 #7).
- Unidad: `cliente_id` opcional en `crearUnidad`, `obtenerUnidad`, `listarUnidades` y la escolta. En `modificarUnidad`, ausente no lo toca y `null` lo quita. `400` si el cliente no existe o está inactivo en `catalogos`; con reserva vigente, `409 unidad_con_reserva_vigente`.
- Proyección: `alcance.cambiado` (consumidor durable `operacion-alcance`) escribe `viajes.alcance_sujeto`; un alcance más viejo que el guardado no gana. Con `Deps.Alcances`, al arrancar se carga el snapshot de `listarAlcances` y su continuación por cursor (un item vacío quita al sujeto); el worker `operacion-alcance` es not-ready hasta converger.

**Cambios:**
- `go.mod`, `go.sum`: pin a `v0.1.0-tracer.41`.
- `migrations/roster/0004_cliente_unidad.sql` (nuevo): `roster.unidad.cliente_id UUID NULL`.
- `migrations/viajes/0006_alcance.sql` (nuevo): `viajes.alcance_sujeto` con `GRANT SELECT, INSERT, UPDATE` a `op_viajes`.
- `internal/alcance/` (nuevo): regla pura (`Para`, `Visible`, `PasoPorAprobado` y su gemela SQL), proyección, consumidor y reconstrucción.
- `ports.go`: puerto `Alcances` (`listarAlcances`, amplía DEC-051 por DEC-149 #20); `ObtenerCliente` en `AtomosCatalogo`. `adapters/http/alcances.go` (nuevo) y `ObtenerCliente` en `adapters/http/aptitud_recursos.go`.
- `operacion.go`, `facultades.go`: `Deps.Alcances`, cableado del consumidor, guarda `exigirAlcance` / `enAlcance` en rutas y fachada, `listarViajes` por ámbito, lectura de `cliente_id: null`.
- `internal/viajes/servicio.go`: `ListarDeClientes` y `HechosAlcance`. `internal/roster/`: `cliente_id` en el alta, la edición y la lectura (`GROUP BY u.id`). `internal/asignacion/servicio.go`: misma lectura en la escolta.
- Pruebas: `internal/alcance/regla_test.go`, `cuerpo_test.go`, `alcance_integration_test.go`, `TestUnidadesClienteId`, `TestWorkersConSubscriberArrancaConsumidorAlcance`. Fixtures de `consultas_integration_test.go`: los roles de monitoreo reciben alcance sobre el viaje que operan; `moduloCompleto` cablea el pool de auditoría.

**Pendiente en `pf-svc-core`:** implementar `ObtenerCliente` en el adaptador en proceso de `AtomosCatalogo`, pasar `Deps.Alcances` (la sub-fachada `Alcances()` de `identidad`) y el `Subscriber`, y aplicar la migración `viajes/0006` y `roster/0004`.

**Verificación:** `gofmt` limpio, `go vet ./...`, `go build ./...`, `go build ./cmd/api`, `go test -count=1 -p 1 ./...` con `OPERACION_TEST_DB` en verde, `arch-test` v0.1.1. Mutantes (quitar la guarda HTTP, el filtro de cliente, el paso por `APROBADO`, el vaciado del snapshot, el orden por `cambiado_en`, la continuación por cursor, el caso de Reacción y la lectura de `null`) hacen fallar su prueba.

**Archivos modificados:**
- `go.mod`, `go.sum`, `.github/workflows/ci.yml`, `README.md`, `CHANGELOG.md`
- `migrations/roster/0004_cliente_unidad.sql`, `migrations/viajes/0006_alcance.sql`
- `internal/alcance/regla.go`, `internal/alcance/proyeccion.go`, `internal/alcance/consumidor.go`, `internal/alcance/reconstructor.go`, `internal/alcance/regla_test.go`
- `ports.go`, `operacion.go`, `facultades.go`, `adapters/http/alcances.go`, `adapters/http/aptitud_recursos.go`
- `internal/viajes/servicio.go`, `internal/roster/servicio.go`, `internal/roster/armado.go`, `internal/asignacion/servicio.go`, `internal/adjuntos/servicio.go`
- `alcance_integration_test.go`, `cuerpo_test.go`, `consultas_integration_test.go`, `roster_integration_test.go`, `workers_test.go`

## 2026-11-09 12:10 — Alta, lectura y edición de unidades del roster (E8-T21, DEC-142)

**Para quién:** el Jefe Operativo y el Administrador en la sección `/roster` del panel (vía `bff` y `pf-svc-core`). Hoy las unidades se siembran por SQL; ahora `operacion` arma el roster con las reglas de DEC-142. Para quien asigna escoltas: una unidad desactivada ya no se puede asignar. Para quien mantiene el servicio: una migración nueva en `roster`, un puerto nuevo hacia `catalogos` y un candado compartido entre el roster y la asignación.

**Resumen:** monta `crearUnidad` (`POST /api/v1/unidades`, 201), `obtenerUnidad` (`GET /api/v1/unidades/{id}`) y `modificarUnidad` (`PATCH /api/v1/unidades/{id}`) y los agrega a `ConsultasAPI` (I3). Solo `jefe_operativo` y `administrador`; otro rol interno 403, el Cliente 404.

**Comportamiento:**
- El `tipo` se deriva del vehículo de `catalogos`: coche → `patrulla` con 1 o 2 custodios, moto → `moto` con exactamente 1. Un `tipo` en el cuerpo es 400 (`additionalProperties: false`).
- 400 `validacion`: vehículo o custodio inexistente o inactivo en `catalogos`, custodios repetidos, lista vacía o de más de dos, o cantidad fuera de la regla del tipo (también al cambiar el vehículo de una unidad).
- 409 `vehiculo_en_otra_unidad` / `custodio_en_otra_unidad`: el vehículo o un custodio ya está en otra unidad **activa** (al crear, al cambiar vehículo o custodios y al reactivar). Una unidad desactivada no cuenta. Lo garantiza la base con índices únicos parciales, también entre altas concurrentes.
- 409 `unidad_con_reserva_vigente`: la unidad tiene reserva en un viaje no terminal; no se cambia vehículo, custodios ni `activa`. Con el viaje terminal, o tras reasignar la escolta, se edita.
- `asignarRecursos` y la reasignación solo reservan unidades del roster: inexistente 400, desactivada 409. La escolta de un viaje cuya unidad reservada no está en el roster es error (antes se omitía en silencio).
- `activa` omitida al crear vale `true`. Sin el puerto `Atomos` cableado, crear o cambiar vehículo/custodios responde 503.

**Cambios:**
- `migrations/roster/0003_exclusividad.sql`: índice único parcial `unidad_vehiculo_activa_unico`; columna `activa` en `roster.unidad_custodio` mantenida por la FK compuesta `(unidad_id, activa) → unidad (id, activa) ON UPDATE CASCADE`; índice único parcial `unidad_custodio_activa_unico`. Idempotente; copia `activa` de las filas existentes.
- `internal/roster/armado.go` (nuevo): `Crear`, `Obtener`, `Modificar`, reglas de tipo y traducción de los índices a 409. `internal/roster/servicio.go`: puertos `Atomos` y `Reservas`.
- `internal/asignacion/servicio.go`: `SinReservaVigente` (guarda de reserva con el rol `op_asignacion`), candado consultivo por unidad compartido con `Asignar`/`Reasignar`, `verificarUnidades` y la escolta sin omisiones.
- `ports.go`: puerto `AtomosCatalogo` (`obtenerVehiculo`, `obtenerCustodio`); `Deps.Atomos`. `adapters/http/aptitud_recursos.go`: el adaptador HTTP lo implementa; `cmd/api` lo cablea.
- `operacion.go`, `facultades.go`: rutas, fachada y facultades (`exigirFacultadInterna`).
- Pruebas: `roster_integration_test.go` (alta, tipo y cantidad, exclusividad de vehículo y custodio con reactivación, alta concurrente, reserva vigente, roles, asignar solo activas) y `TestSinReservaVigente`/`TestAsignarSoloUnidadesActivasDelRoster` en `internal/asignacion`. Fixtures ajustados: los de asignación siembran sus unidades en el roster; `TestEscoltaDelViaje` ya no pone un custodio en dos unidades activas.

**Verificación:** `gofmt` limpio, `go vet ./...`, `go build ./...`, `go test -count=1 -p 1 ./...` con `OPERACION_TEST_DB` en verde, `arch-test` v0.1.1 OK. 16 mutantes (quitar cada índice, la cascada, la guarda, el candado, la verificación del roster, cada validación y cada facultad) hacen fallar su prueba.

**Archivos modificados:**
- `migrations/roster/0003_exclusividad.sql`, `internal/roster/armado.go`, `internal/roster/servicio.go`
- `internal/asignacion/servicio.go`, `internal/asignacion/servicio_integration_test.go`
- `operacion.go`, `facultades.go`, `ports.go`, `adapters/http/aptitud_recursos.go`, `cmd/api/main.go`
- `roster_integration_test.go`, `consultas_integration_test.go`, `README.md`, `CHANGELOG.md`

## 2026-11-05 15:49 — Un cliente solo lista y lee sus propios viajes (DEC-112, DEC-132)

**Para quién:** el portal del cliente, que entra por el `bff` en `pf-svc-core`. Antes, `listarViajes` y `obtenerViaje` en proceso no acotaban por cliente: un cliente veía en "Mis viajes" los viajes de todas las empresas y podía leer el seguimiento de cualquiera con su id. Ahora, para audiencia Cliente, la lista solo trae viajes con `cliente_id` igual a su tenant y el detalle de un viaje ajeno responde 404 (no 403, para no confirmar que existe). Un cliente sin tenant no ve nada. Los internos ven lo mismo que antes.

**Cambios:**
- `operacion.go`: `consultas.ListarViajes` y `consultas.ObtenerViaje` leen los claims; con audiencia Cliente acotan al tenant (`tenantDeCliente`). Sin claims (llamadas de sistema en core) no se acota, igual que hoy.
- `internal/viajes/servicio.go`: `ListarDeCliente` agrega `cliente_id = tenant` al `WHERE`, antes del cursor, así que la paginación sigue siendo correcta. `Listar` no cambia para internos.
- `consultas_integration_test.go`: `TestConsultasAislamientoCliente` (dos clientes; lista, detalle ajeno → 404, cliente sin tenant, interno ve todos). Falla sobre `pf-op-d` sin este cambio.

**Verificación:** `gofmt` limpio, `go vet ./...`, `go build ./...`, `go test -count=1 -p 1 ./...` con `OPERACION_TEST_DB` en verde, `arch-test` v0.1.1 y v0.1.9 OK.

## 2026-11-04 17:49 — Rechazo por rol: 403 en vez de 401 (incidencias y arista de cliente, DEC-132 / DEC-111 #3)

**Para quién:** el `bff`, `pf-svc-core` y el panel. En el recorrido de demo, un monitorista que resolvía una incidencia (`PATCH /api/v1/viajes/{id}/incidencias/{iid}`) recibía 401 `no_autorizado`; el frontend lo puede leer como sesión vencida. El contrato declara 403 y DEC-132 fija 403 para un interno sin permiso. Para quien mantiene el servicio: tres rechazos cambian de categoría, sin cambio de lógica.

**Resumen:** los rechazos de un llamador autenticado sin la facultad pasan a `platformerrors.NewProhibido` (403 `prohibido`, `platform-go v0.1.9`). Sin claims sigue siendo 401.

**Comportamiento:**
- `abrirIncidencia` con un rol fuera de monitorista/supervisor/coordinador/administrador: 403.
- `resolverIncidencia` con un rol fuera de supervisor/coordinador/administrador (p. ej. monitorista): 403.
- `transicionarViaje` de un cliente sobre su propio viaje hacia una arista que no es `CANCELADO`/`RECHAZADO_POR_CLIENTE`: 403 (DEC-111 #3). Esto cierra la inconsistencia "contrato 403, operacion 401" que DEC-111 dejó diferida. El viaje ajeno sigue en 404.
- Sin cambio: las guardas de `exigirFacultad` y del cierre ya respondían 403; los "sin claims" de la fachada siguen en 401; las rutas HTTP rechazan token ausente o inválido con 401 en el middleware.

**Cambios:**
- `internal/viajes/incidencia.go`: `AbrirIncidencia` y `ResolverIncidencia` usan `NewProhibido`.
- `internal/viajes/transicion.go`: la guarda de arista de cliente usa `NewProhibido`; comentario actualizado.
- Pruebas con status literal: `TestConsultasIncidencias` (jefe_operativo abre: 403 por fachada y HTTP; monitorista resuelve: 403 por fachada y por HTTP con cuerpo `prohibido`), `TestResolverIncidenciaSoloSupervisorOAdmin` (monitorista: 403), `TestCoordinadorAbreYResuelveIncidencia` (rol retirado `operador`: 403), `TestClienteAristaNoPermitidaRechazada` (cliente aprueba: 403).

**Archivos modificados:**
- `internal/viajes/incidencia.go`, `internal/viajes/transicion.go`
- `consultas_integration_test.go`, `internal/viajes/incidencia_integration_test.go`, `internal/viajes/transicion_integration_test.go`
- `CHANGELOG.md`

## 2026-11-04 16:47 — Ficha técnica del viaje: `obtenerFicha` / `guardarFicha` (E8-T12, DEC-104, `tracer.37`)

**Para quién:** el `bff`, `pf-svc-core` y el monitorista. La ficha del panel (E8-T12) corría contra un mock porque `operacion` no guardaba tracto, contenedores ni GPS. Para quien mantiene el servicio: una migración nueva de columnas sobre `viajes.viaje`.

**Resumen:** monta `obtenerFicha` (`GET /api/v1/viajes/{id}/ficha`) y `guardarFicha` (`PATCH`, mismo path) y los agrega a `ConsultasAPI`. Forma de DEC-104: `tracto` objeto `{placas, economico, marca, modelo, color}` o `null`, `contenedores` 0..N `{economico, placas, sello, color}`, `gps_ids`. Todo opcional. `tipo_servicio` no entra (es del viaje, solo lectura).

**Comportamiento:**
- Leer: solo audiencia Interno; el Cliente recibe 404 (DEC-132). Guardar: `monitorista`, `supervisor`, `coordinador` y `administrador` (DEC-060 #2); otro rol, 403. Sin claims, 401. Viaje inexistente, 404.
- Guardado parcial: propiedad ausente no se toca; `contenedores`/`gps_ids` presentes reemplazan la lista y `[]` la borra; `"tracto": null` borra el tracto. Un contenedor sin datos se descarta; `gps_ids` repetidos se deduplican conservando el orden; un texto vacío o de solo espacios cuenta como ausente. Campo desconocido, 400.
- En la fachada en proceso, `Tracto` nil no toca el tracto y `&Tracto{}` lo borra: el tipo generado no distingue `null` de ausente, así que quien recibe el JSON traduce `"tracto": null` a `&Tracto{}` (el handler HTTP de aquí ya lo hace).
- Editable en cualquier estado: la ficha no gatea transiciones en V1 (DEC-104 #3). Los `gps_ids` no se validan contra `catalogos` (son referencias, DEC-104 #5).
- Sin evento ni auditoría: el registro no declara evento, y `op_viajes` no tiene `GRANT` sobre `auditoria`.

**Cambios:**
- `migrations/viajes/0005_ficha_tecnica.sql` (nuevo): columnas `tracto_placas`, `tracto_economico`, `tracto_marca`, `tracto_modelo`, `tracto_color` (`TEXT`), `contenedores` (`JSONB`, default `[]`) y `gps_ids` (`UUID[]`, default `{}`) en `viajes.viaje`. Idempotente; sin `GRANT` (`op_viajes` ya tiene `SELECT/INSERT/UPDATE` sobre la tabla). La columna `tracto TEXT` de 0001, sin uso, se deja.
- `internal/viajes/ficha.go` (nuevo): `ObtenerFicha`, `GuardarFicha` (un solo `UPDATE` con las columnas presentes) y `fichaDe`.
- `facultades.go`: entrada `guardarFicha`.
- `operacion.go`: rutas, `handleObtenerFicha`, `handleGuardarFicha` (rechaza campos desconocidos y detecta `"tracto": null`), `Module.ficha`, `Module.guardarFicha`, `consultas.ObtenerFicha` y `consultas.GuardarFicha`.
- Pruebas: `TestConsultasFicha` (ficha vacía; guardado con contenedor vacío descartado y GPS deduplicados; `gps_ids: []` parcial; `"tracto": null` por HTTP; campo desconocido 400; jefe_operativo 403 por fachada y HTTP; Cliente 404; viaje inexistente 404).

**Migración:** `migrations/viajes/0005_ficha_tecnica.sql`. La toma el embed `viajes/*.sql`; el aplicador de `pf-svc-core` (`cmd/migrate`) la corre en la fase 2 con el ejecutor del rol `op_viajes`.

**Archivos modificados:**
- `migrations/viajes/0005_ficha_tecnica.sql`, `internal/viajes/ficha.go`
- `facultades.go`, `operacion.go`
- `consultas_integration_test.go`, `consultas_test.go`
- `CHANGELOG.md`

## 2026-11-04 16:44 — Histórico de incidencias del viaje: `listarIncidencias` (E8-T13, `tracer.37`)

**Para quién:** el `bff`, `pf-svc-core` y el histórico del panel (E8-T13, DEC-105). El panel solo veía las incidencias abiertas (en `obtenerViaje`); ahora lee el histórico completo.

**Resumen:** monta `listarIncidencias` (`GET /api/v1/viajes/{id}/incidencias`) y lo agrega a `ConsultasAPI`. Devuelve `PaginaIncidencias`: abiertas (`en_atencion`) y resueltas (`resuelta`, con `resuelta_en`), ordenadas por apertura, 50 por página con cursor keyset sobre `(abierta_en, id)`.

**Comportamiento:**
- Solo audiencia Interno, cualquier rol interno; el Cliente recibe 404 (DEC-132, como `obtenerAsignacion`); sin claims, 401. Sin acotar por tenant (DEC-129).
- El estado se deriva de `cerrada_en`, igual que al abrir y resolver.
- Un viaje sin incidencias, o inexistente, da página vacía (como `listarEstadias`).
- Cursor ilegible: 400.

**Cambios:**
- `internal/viajes/incidencia.go`: `ListarIncidencias` sobre `viajes.condicion_viaje` (`tipo = 'INCIDENCIA'`), con el pool de `op_viajes`.
- `facultades.go`: `exigirInterno`, la guarda de lectura interna.
- `operacion.go`: ruta, `handleListarIncidencias`, `Module.incidencias` y `consultas.ListarIncidencias`.
- Pruebas: `TestConsultasListarIncidencias` (una resuelta y una abierta con su `tipo_interno` literal, por fachada y HTTP; Cliente 404). El avance del cursor se comprobó con una prueba desechable (página 2 trae solo la segunda incidencia); no se versiona porque exige más de 50 filas por la vía pública.

**Migración:** ninguna.

**Archivos modificados:**
- `internal/viajes/incidencia.go`
- `facultades.go`, `operacion.go`
- `consultas_integration_test.go`, `consultas_test.go`
- `CHANGELOG.md`

## 2026-11-04 16:43 — Fecha/hora del servicio antes de aprobar: `completarFechaHora` (E8-T9, `tracer.37`)

**Para quién:** el `bff`, `pf-svc-core` y el jefe operativo. Una solicitud de cliente sin fecha/hora no se podía aprobar desde el panel: la guarda `fecha_hora_servicio_definida` (DEC-010 #2) la exige y no había forma de escribirla.

**Resumen:** monta `completarFechaHora` (`PATCH /api/v1/viajes/{id}/fecha-hora`, el contrato dice `PATCH`) y lo agrega a `ConsultasAPI`. Reemplaza `fecha_hora_servicio` y devuelve el `Viaje`. No es cambio de estado.

**Comportamiento:**
- Solo `jefe_operativo` y `administrador` (DEC-060 #1, E1-T3). Otro rol, 403; sin claims, 401.
- Viaje inexistente, 404. Viaje terminal, 409 con `codigo` `viaje_en_estado_terminal`. Cuerpo sin la fecha, 400.
- No publica evento ni escribe auditoría: el registro de eventos no declara uno, y `op_viajes` no tiene `GRANT` sobre `auditoria` (igual que `fijarEta`).

**Cambios:**
- `internal/viajes/servicio.go`: `CompletarFechaHora`. `FijarEta` y `CompletarFechaHora` comparten `editarNoTerminal`, que bloquea la fila (`FOR UPDATE`) contra una transición concurrente a terminal. `leerViaje` es la lectura del agregado que ahora usan `Obtener` y `editarNoTerminal`.
- Corrección en `fijarEta`: su 409 ahora lleva el `codigo` `viaje_en_estado_terminal` que el contrato declara (antes, el genérico de la categoría).
- `facultades.go`: entrada `completarFechaHora`.
- `operacion.go`: ruta, `handleCompletarFechaHora`, `Module.fechaHora` y `consultas.CompletarFechaHora`.
- Pruebas: `TestConsultasCompletarFechaHora` (aprobar sin fecha falla; tras completarla con `2026-11-20T15:30:00Z` se aprueba; monitorista 403; viaje terminal 409 con el código, por fachada y HTTP).

**Migración:** ninguna.

**Archivos modificados:**
- `internal/viajes/servicio.go`
- `facultades.go`, `operacion.go`
- `consultas_integration_test.go`, `consultas_test.go`
- `CHANGELOG.md`

## 2026-11-04 16:41 — Roster de unidades: `listarUnidades` (E8-T10, `tracer.37`)

**Para quién:** el `bff` y `pf-svc-core`. La pantalla de asignar escolta (E8-T10) corría contra un mock porque `operacion` no leía el roster; ahora lo lee por HTTP y en proceso.

**Resumen:** monta `listarUnidades` (`GET /api/v1/unidades`) y lo agrega a `ConsultasAPI`. Devuelve `PaginaUnidades`: cada unidad con `id`, `tipo`, `vehiculo_id`, `custodios_ids` (ordenados) y `activa`, activas e inactivas, ordenadas por `id`, 50 por página con cursor opaco. Sin aptitud (el contrato no la expone en V1).

**Comportamiento:**
- Solo `jefe_operativo` y `administrador` (DEC-060 #1). Otro rol interno o el cliente recibe 403; sin claims, 401. Sin acotar por tenant (DEC-129).
- Cursor ilegible: 400.
- La facultad vive en `facultades.go` (tabla por `operationId`), compartida por HTTP y en proceso (I3).

**Cambios:**
- `internal/roster/servicio.go` (nuevo): `Listar` con el pool de `op_roster`, dueño del esquema (I1). `Escanear` y `Columnas` son la única copia del mapeo fila → `Unidad`.
- `internal/asignacion/servicio.go`: `Escolta` reusa `roster.Escanear` en lugar de su copia del mapeo. Sin cambio de comportamiento.
- `facultades.go` (nuevo): `exigirFacultad` y la tabla `facultades`.
- `operacion.go`: ruta, `handleListarUnidades`, `Module.unidades` y `consultas.ListarUnidades`.
- Pruebas: `TestConsultasListarUnidades` (patrulla activa con dos custodios y moto inactiva con uno, por fachada y HTTP; monitorista 403; cursor ilegible 400 por ambos caminos).

**Migración:** ninguna.

**Archivos modificados:**
- `internal/roster/servicio.go`, `internal/asignacion/servicio.go`
- `facultades.go`, `operacion.go`
- `consultas_integration_test.go`, `consultas_test.go`
- `CHANGELOG.md`

## 2026-11-04 16:40 — platform-go v0.1.9: un token sin rol ni audiencia se rechaza

**Para quién:** quien llama a `operacion` con un token. Un token verificado que no trae claim `audiencia` ni `rol` ahora recibe 401 `no_autorizado`; antes se tomaba como audiencia Interno, que no se acota por tenant (DEC-129). Los tokens con `audiencia` explícita, con `rol` `cliente` o con cualquiera de los roles internos se comportan igual que antes.

**Cambios:**
- `go.mod`/`go.sum`: `pf-pkg-platform-go` v0.1.8 → v0.1.9 (PR #41 de platform-go). Sin cambio de código.

**Verificación:** `gofmt` limpio, `go vet ./...`, `go build ./...` (incluye `./cmd/...`), `go test ./...` sin BD y con `OPERACION_TEST_DB` (Postgres 16 local), `arch-test` (v0.1.1 del CI y v0.1.9) en verde. Ninguna prueba arma un token sin rol contra el `auth.Verifier` real (las que usan claims sin rol pasan por autenticadores falsos), así que no se tocó ningún fixture.


## 2026-11-04 15:11 — Escolta vigente del viaje: `obtenerAsignacion` (E8-T18, `tracer.37`)

**Para quién:** el `bff` y `pf-svc-core`. El detalle de Reacción (`obtenerEmergencia`, DEC-121 #2) exige la escolta del viaje y `operacion` no tenía ninguna lectura de la asignación vigente; ahora la tiene por HTTP y en proceso.

**Resumen:** monta `obtenerAsignacion` (`GET /api/v1/viajes/{id}/asignacion`) y la agrega a `ConsultasAPI`. Devuelve `EscoltaVigente`: las unidades de la asignación vigente, cada una con su `tipo`, `vehiculo_id`, `custodios_ids` y `activa` del roster, ordenadas por `id`. Sin asignación vigente (viaje aún no asignado o ya liberado) responde 200 con `unidades: []`.

**Comportamiento:**
- Solo audiencia Interno. El Cliente recibe 404 (DEC-132); sin claims, 401. La guarda vive en `Module.escolta`, compartida por HTTP y en proceso (I3).
- Tras reasignar, solo aparece la escolta nueva.
- Una unidad reservada que no existe en el roster se omite (`Asignar` aún no valida contra `roster.unidad`; comentario `shortcut` en `Escolta`).

**Cambios:**
- `internal/asignacion/servicio.go`: `Escolta` lee asignación vigente + reservas + `roster.unidad` + `roster.unidad_custodio` con el pool de `op_asignacion`, que ya tenía `SELECT` sobre esas tablas. Sin migración.
- `operacion.go`: ruta `GET /api/v1/viajes/{id}/asignacion`, `handleObtenerAsignacion`, `escolta` (guarda) y `consultas.ObtenerAsignacion`.
- `go.mod`: `api-client-go` `v0.1.0-tracer.36` → `v0.1.0-tracer.37`.
- Pruebas: `TestEscoltaDelViaje` (viaje sin asignación → `[]`; dos unidades con tipo, vehículo y custodios; tras reasignar solo la nueva) y `TestConsultasObtenerAsignacion` (interno 200 por fachada y HTTP con `unidades: []`, Cliente 404, sin claims 401).

**Migración:** ninguna.

**Archivos modificados:**
- `internal/asignacion/servicio.go`, `internal/asignacion/servicio_integration_test.go`
- `operacion.go`, `consultas_integration_test.go`
- `go.mod`, `go.sum`

## 2026:11:04 — Evidencia del viaje: adjuntos con URL de vida corta (E6-T4 / E6-HU-027)

**Para quién:** `pf-svc-core` y el `bff`, que ya reenvían las tres operaciones de adjuntos pero no tenían servicio detrás. Esto desbloquea que la evidencia del viaje responda de extremo a extremo. Para quien mantiene el servicio: un módulo nuevo `internal/adjuntos`, con la metadata en `bitacora` y los bytes fuera del servicio.

**Resumen:** monta las tres operaciones de `operacion.yaml`: `listarAdjuntos` (GET /api/v1/viajes/{id}/adjuntos), `crearIntencionSubidaAdjunto` (POST .../adjuntos/intenciones-subida, 201) y `descargarAdjunto` (GET .../adjuntos/{aid}/descarga). Los BYTES no pasan por el servicio: la subida y la descarga usan una URL de vida corta que firma el puerto `AlmacenObjetos`. La metadata vive en `bitacora.adjunto` (rol `op_bitacora`); cada acceso deja su rastro de auditoría en la tx del rol `op_auditoria` vía el interceptor (P3, E1-T7). Se añaden a `ConsultasAPI` para que `core` las cablee en proceso con paridad I3.

**Sube el pin de contrato** de `tracer.24` a `tracer.36`. El salto no provocó renombres de enum; `go build` limpio.

**Tres atajos documentados, cada uno con su deuda:**
- **Almacén de objetos: stub (DT-14).** El único adaptador de `AlmacenObjetos` es `AlmacenStub`: firma una URL de marcador, no habla con ningún almacenamiento. El adaptador real (MinIO) espera ADR 32. La metadata, la auditoría y el contrato quedan completos.
- **Escaneo antivirus: inerte (DT-13).** `estado_escaneo` nace `pendiente` (lo que dice el contrato) y nada lo mueve; no existe escáner. La descarga NO se bloquea por escaneo (una guarda sin escáner bloquearía todo). El grant de `op_bitacora` es SELECT+INSERT, sin UPDATE: no hay transición de estado posible. Pendiente de Seguridad (brief E8-T17).
- **Alcance por unidad/tenant: por rol (DT-07).** El caso de uso no verifica alcance fino; la autorización es la audiencia Interna del middleware más el filtro por rol de monitoreo que aplica el `bff`. Mismo shortcut que el resto de `operacion`.

**Cambios:**
- `internal/adjuntos/servicio.go` (nuevo): casos de uso Listar, CrearIntencionSubida (inserta metadata `pendiente` + audita + firma URL), Descargar (lee + 404 + audita + firma URL).
- `internal/adjuntos/almacen.go` (nuevo): puerto `AlmacenObjetos` y `AlmacenStub`.
- `migrations/bitacora/0004_adjunto.sql` (nuevo): tabla `bitacora.adjunto` con CHECK de `estado_escaneo` y grant acotado SELECT+INSERT para `op_bitacora`.
- `operacion.go`: tres handlers, tres rutas, el campo y el cableado en `New`, y los tres métodos en `ConsultasAPI` + `consultas`.
- `go.mod`/`go.sum`: pin a `tracer.36`.
- Pruebas: `internal/adjuntos/almacen_test.go` (stub, sin Postgres) y `servicio_integration_test.go` (metadata `pendiente`, validación, descarga, 404 por categoría `NoEncontrado`, y que `op_bitacora` no puede UPDATE/DELETE el adjunto). Verifiqué que el test del 404 detecta la regresión: mutar el 404 a un error genérico lo rompe.

**Verificación:** `gofmt` limpio, `go build/vet ./...`, `go build ./cmd/api`, `go test ./...` con `OPERACION_TEST_DB` contra Postgres local (todos los paquetes), `arch-test` (v0.1.1) OK. El puerto stub no añadió aristas salientes.

**Siguiente (fuera de este PR):** `pf-svc-core` sube el pin del `bff` a v0.1.14 y de `operacion`, y cablea el adaptador en proceso de los tres métodos; el almacén real y el escaneo son DT-14 y DT-13.

**Archivos modificados:**
- `operacion.go`, `go.mod`, `go.sum`
- `internal/adjuntos/servicio.go`, `internal/adjuntos/almacen.go`
- `internal/adjuntos/almacen_test.go`, `internal/adjuntos/servicio_integration_test.go`
- `migrations/bitacora/0004_adjunto.sql`
- `CHANGELOG.md`

## 2026:11:02 19:21 — Roles de incidencia alineados con DEC-060 (monitorista y coordinador)

**Para quién:** el monitorista, que en la demo no podía abrir una incidencia (401 "el rol monitorista no puede abrir una incidencia", medido en el smoke del flujo interno sobre core), y el coordinador, que no podía abrir ni resolver. Para quien mantiene el servicio: era el único lugar que seguía usando el rol retirado `operador` (previo a DEC-045).

**Resumen:** abrir una incidencia queda para `monitorista`, `supervisor`, `coordinador` y `administrador`; resolverla, para `supervisor`, `coordinador` y `administrador` (E1-T6, DEC-060). El rol `operador` deja de abrir. Reacción y cliente siguen rechazados (DEC-028).

**Cambios:**
- `internal/viajes/incidencia.go`: `rolesQuePuedenAbrirIncidencia` y `rolesQuePuedenResolverIncidencia` con los roles de DEC-060; doc comments al día.
- `internal/viajes/incidencia_integration_test.go`: las pruebas usan `monitorista` en lugar de `operador`; nueva `TestCoordinadorAbreYResuelveIncidencia` (coordinador abre y resuelve; `operador` recibe `NoAutorizado`).

**Sin cambio de contrato ni de HTTP:** solo cambia qué roles pasan la guarda.

**Archivos modificados:**
- `internal/viajes/incidencia.go`
- `internal/viajes/incidencia_integration_test.go`

## 2026:11:02 17:54 — Flujo interno del panel en la fachada en proceso (bff como única puerta pública)

**Para quién:** `pf-svc-core`, que cablea en proceso el puerto `OperacionPort` de bff. El Lead decidió que bff sea la única puerta pública; para que el panel interno deje de llamar las rutas nativas de operacion, bff necesita estas operaciones en la fachada. Para quien mantiene el servicio: cada método llama al mismo caso de uso que su ruta HTTP, así que no hay dos reglas que mantener.

**Resumen:** `ConsultasAPI` gana `FijarEta`, `AsignarRecursos`, `RegistrarEntradaBitacora`, `AbrirIncidencia`, `ResolverIncidencia`, `ListarEstadias`, `AbrirEstadia` y `CerrarEstadia` (operationIds de `operacion.yaml`, DEC-105). Cada uno delega en el caso de uso de su handler (paridad I3). Las que usan actor (asignar: sujeto para la auditoría; bitácora: sujeto como autor; incidencias: rol) lo leen de los claims del ctx y sin claims devuelven `NoAutorizado`, como `CrearViaje`/`TransicionarViaje`. ETA y estadías no usan actor, igual que sus handlers.

**Cambios:**
- `operacion.go`: ocho métodos nuevos en `ConsultasAPI` y su implementación; el doc comment ya no dice que la asignación queda fuera de la fachada.
- `consultas_test.go`: la réplica del puerto de bff incluye los ocho métodos.
- `consultas_integration_test.go`: por familia (ETA, asignación, bitácora, incidencias, estadías), un camino feliz y un rechazo que da el mismo status por la fachada y por la ruta HTTP (404, 409, 400, 401, 404); asignación y bitácora sin claims dan `NoAutorizado`.

**Sin cambio de contrato ni de HTTP:** los tipos ya existen en el pin `tracer.24`; las rutas HTTP no se tocaron.

**Archivos modificados:**
- `operacion.go`
- `consultas_test.go`
- `consultas_integration_test.go`

- `CHANGELOG.md`

## 2026:11:02 16:54 — Transición de viaje en la fachada en proceso (E9-T7/E8-T14)

**Para quién:** `pf-svc-core`, que cablea el puerto `OperacionPort` de bff en proceso. bff v0.1.12 reenvía `transicionarViaje` y core no compilaba sin este método. Para quien mantiene el servicio: la transición en proceso y la HTTP comparten caso de uso, así que no hay dos reglas que mantener.

**Resumen:** `ConsultasAPI` gana `TransicionarViaje(ctx, id, body)`. Llama al mismo `viajes.Transicionar` que `POST /api/v1/viajes/{id}/transiciones`, con rol, audiencia y tenant tomados de los claims del ctx (paridad I3). Sin claims devuelve `NoAutorizado`: la guarda del cierre necesita el rol y el aislamiento de cliente la audiencia y el tenant.

**Cambios:**
- `operacion.go`: método `TransicionarViaje` en `ConsultasAPI` y su implementación; el doc comment ya no dice que la transición queda fuera de la fachada.
- `consultas_test.go`: la réplica del puerto de bff incluye `TransicionarViaje`.
- `consultas_integration_test.go` (nuevo): por la fachada, SOLICITADO→APROBADO avanza; APROBADO→EN_DESTINO da 409 igual que la ruta HTTP; sin claims da `NoAutorizado` y el viaje no se mueve.

**Sin cambio de contrato ni de HTTP:** los tipos ya existen en el pin `tracer.24`; la ruta HTTP no se tocó.

**Archivos modificados:**
- `operacion.go`
- `consultas_test.go`
- `consultas_integration_test.go`
- `CHANGELOG.md`

## 2026-10-30 — Crear solicitud desde el portal cliente: cliente_id derivado del tenant (E9-T4, DEC-112)

**Para quién:** el portal cliente, que ahora puede crear una solicitud de viaje sin capturar su propio cliente_id. Para quien mantiene el servicio: la regla "cliente = tenant" (DEC-112) deja de ser un pendiente en `Crear` y pasa a código.

**Resumen:** `viajes.Crear` recibe el tenant del creador además del rol. Para rol `cliente`, el `cliente_id` del viaje se deriva de ese tenant (DEC-112: `tenant_id == cliente_id`) y un `cliente_id` en el cuerpo se ignora: el cliente no captura su propio id (DEC-112 #5) y no puede crear viajes de otro cliente. El rol interno sigue mandando `cliente_id` en el cuerpo (selector de cliente, E8-T11), y sin él sigue siendo 400.

**Por qué:** antes `Crear` rechazaba todo `cliente_id` null con un 400, incluido el del portal cliente, con un `shortcut:` que declaraba pendiente derivarlo del token. Eso bloqueaba E9-T4 (crear solicitud). DEC-112 ya había ratificado la igualdad tenant/cliente y `operacion` ya la usaba para el aislamiento de transición (E9-T7); esta ola la aplica también al alta.

**Cambios:**
- `internal/viajes/servicio.go`: `Crear(ctx, in, rol, tenant)`. Deriva `cliente_id` del tenant para rol cliente; constante `rolCliente` (reusada en `estadoInicialPara`).
- `operacion.go`: `CrearViaje` pasa `claims.TenantID` a `Crear`.
- Tests: `servicio_integration_test.go` afirma que un cliente crea sin `cliente_id` y el id queda derivado del tenant; el caso "sin cliente_id falla" pasa a rol interno. Helpers de `cierre`/`transicion` ajustados a la firma nueva.

**Shortcut (DEC-112, no lo cierra esta ola):** la igualdad tenant==cliente_id es correcta en lógica, pero su blindaje end-to-end depende de la semilla de tenants, del alta que fije `identidad.tenant.id == catalogos.cliente.id`, y de DEC-045 (vínculo usuario↔cliente). Anotado en el código.

**Sin cambio de contrato:** `cliente_id` ya era opcional en `CrearViajeEntrada` (bff y operacion). El bff reenvía igual; no requiere cambios.

**Verificación:** `gofmt`, `go vet ./...`, `go build ./... && go build ./cmd/api`, `go test ./...` (integración contra Postgres) y `arch-test` en verde.

## 2026-10-30 — Ola C: cierre con 403 y código de máquina en los conflictos (E8-T14 A3/B1, DEC-111)

**Para quién:** el portal cliente y el panel interno, que ahora pueden distinguir por qué falló un cierre sin leer el texto del mensaje. Para quien mantiene el servicio: la facultad de cierre deja de confundirse con "sin autenticar".

**Resumen:** sube el pin de `pf-pkg-platform-go` a `v0.1.8` y adopta la taxonomía de la Ola C en el cierre del viaje. Los dos conflictos de `validarCierre` pasan a llevar un código de máquina estable: `cierre_anticipado_solo_por_incidencia` (cierre desde `EN_TRANSITO` con motivo distinto de `por_incidencia`) y `cierre_anticipado_requiere_incidencia` (cierre anticipado sin condición `INCIDENCIA` abierta). La facultad de cierre (rol sin permiso) pasa de `NoAutorizado` (401) a `Prohibido` (403): el actor está autenticado, le falta la facultad. El responder emite `CodigoDe(err)` en vez de `Category.String()`, así el código específico viaja en el cuerpo.

**Por qué:** antes los dos conflictos salían con el código genérico `conflicto` y la distinción vivía solo en el mensaje libre, que el cliente no debe parsear. Los códigos ya estaban documentados en la descripción del 409 del contrato (`operacion.yaml`); esta ola los hace reales en runtime. Es A3/B1 de E8-T14, diferido en DEC-111 hasta tener la pieza de plataforma.

**Cambios:**
- `internal/viajes/transicion.go`: los dos `NewConflicto` del cierre pasan a `NewConflictoCodigo` con su código; los dos `NewNoAutorizado` de la facultad de cierre pasan a `NewProhibido`.
- `operacion.go`: `escribirError` emite `platformerrors.CodigoDe(err)`.
- `internal/viajes/cierre_integration_test.go`: dos aserciones nuevas afirman el código específico que el cliente observa.
- Pin de plataforma a `v0.1.8`.

**Verificación:** `gofmt`, `go vet ./...`, `go build ./... && go build ./cmd/api`, `go test ./...` (integración contra Postgres) y `arch-test` en verde. Sin renombres de enum al subir el pin (§8 no aplica: fue bump de plataforma, no de contratos).

## 2026-10-29 — E8-T14: motivo de cierre tipado (`motivo_cierre`) y retiro de `bitacora`

**Resumen:** `validarCierre` lee el motivo del campo tipado `motivo_cierre` (enum `MotivoCierre` del contrato `tracer.24`) en vez de `causa`, cerrando el atajo que el propio código marcaba. Se retira `bitacora` del catálogo de motivos (DEC-113: era una cita a DEC-013 sin respaldo, y en código nunca tuvo lógica distinta de `normal`). Los motivos válidos quedan en `normal` y `por_incidencia`; un cierre con `bitacora` o cualquier valor fuera del enum pasa de aceptado a rechazado (400). El pin de contrato sube de `tracer.21` a `tracer.24`.

**Para quién:** desbloquea E8-T14 en el panel interno. El motivo de cierre ahora es un enum generado, no texto libre en `causa`. El `bff` propaga el campo (paso A.3). La ventana de escritura de la conversación la sigue decidiendo `mensajeria` por el motivo (3 días / 6 meses, DEC-030/041); `operacion` no cambia ahí.

**Cambios:** `internal/viajes/transicion.go`: catálogo de motivos sin `bitacora` (constantes derivadas de `operclient.Normal`/`PorIncidencia`); `validarCierre` lee `in.MotivoCierre` (puntero a enum) en vez de `in.Causa`; mensajes de validación actualizados. `causa` se conserva para la fila de transición, el payload del evento y el motivo de rechazo de AI27 (DEC-020 #2), que no cambian.

**Bump de pin (git-workflow §8):** sin renombres de enum que rompieran el build; `go build ./...` limpio tras el `go get`.

**Verificación:** `gofmt`, `go vet ./...`, `go build ./...` y `go test ./...` en verde contra Postgres 16. Tests de cierre migrados a `motivo_cierre` (helper `ptrMotivo`); caso nuevo `TestCierreMotivoInvalidoRechazado` confirma que `bitacora` ahora se rechaza. Los demás casos de cierre y la transición de cliente (E9-T7) siguen verdes.

## 2026-10-29 — E9-T7: aislamiento y facultades del cliente en la transición del viaje

**Resumen:** `Transicionar` ahora acota lo que un actor de audiencia Cliente puede hacer sobre un viaje (DEC-111). Tres guardas nuevas, aplicadas solo a audiencia Cliente (un actor Interno conserva el comportamiento previo): (1) aislamiento por tenant — el cliente solo transiciona su propio viaje, comparando el `tenant_id` del token contra `viaje.cliente_id` (tenant = cliente, DEC-112); un viaje ajeno devuelve 404, no 403, para no revelar que existe; (2) el cliente solo puede pedir `CANCELADO` o `RECHAZADO_POR_CLIENTE`, cualquier otra arista se rechaza por facultad (401); (3) motivo obligatorio (texto libre) en cancelar y rechazar del cliente (supera DEC-020 #7). La firma de `Transicionar` gana `audiencia` y `tenantID` (strings planos, derivados de los claims en el handler; no se acopla el dominio a `auth`).

**Para quién:** desbloquea la transición de viaje para el portal cliente (E9-T7). El `bff` reenviará a `operacion.transicionarViaje` una vez publicada la superficie de cliente (ola de contrato `tracer.23`, pendiente). Hasta entonces esta guarda ya protege la ruta interna.

**Shortcut (DEC-112):** la igualdad tenant = cliente es regla de dominio ratificada, pero su garantía end-to-end depende de la semilla de tenants, del alta que iguala los UUID y del vínculo usuario↔cliente (DEC-045), aún pendientes. La comparación es correcta en lógica; su blindaje real llega cuando esas piezas existan.

**Verificación:** `gofmt`, `go vet`, `go build ./...` y `go test ./...` en verde contra Postgres 16 (incluye cuatro casos nuevos de cliente: cancela su viaje, cancela sin motivo, cancela viaje ajeno → 404, arista no permitida → rechazo; y los seis de cierre siguen pasando).

## 2026-10-28 — E3-T1: publicar viaje.mensajeria_habilitada al crear el viaje

**Resumen:** al crear un viaje, operacion publica ahora `viaje.mensajeria_habilitada` en la MISMA transacción que `viaje.creado`, para que mensajeria cree la conversación del viaje (E3-T1, DEC-016 #1). Hasta ahora solo se emitía `viaje.creado`, así que el consumidor de mensajeria no tenía disparador real. Se emite siempre al crear, sin importar el estado inicial (SOLICITADO del cliente o APROBADO del interno): la conversación existe por viaje, no por estado.

**Para quién:** para `mensajeria`, consumidor durable de `viaje.mensajeria_habilitada` (registro.tipos.yaml). Sin este evento, la conversación de un viaje nunca se crearía.

**Cambios:**
- `internal/viajes/servicio.go`: `Crear` publica un segundo `outbox.Event{Tipo:"viaje.mensajeria_habilitada"}` tras `viaje.creado`, mismo `AgregadoID` (viaje_id), payload `{viaje_id, cliente_id, creado_en}`. El `cliente_id` va porque es la fuente del tenant/alcance de la conversación aguas abajo (DEC-049, DEC-045 #8).
- `internal/viajes/servicio_integration_test.go`: `TestCrearObtenerListar` afirma ahora 1 fila de `viaje.mensajeria_habilitada` en el outbox, además de `viaje.creado`.

**Verificación:** `go build/vet ./...`, `gofmt`, `arch-test` verdes. `go test ./internal/viajes/` contra Postgres 16 real: `TestCrearObtenerListar` PASS.

## 2026-10-28 — tracer.21: subir el pin de contrato (ficha técnica E8-T12 / histórico E8-T13)

**Resumen:** se sube el pin de `pf-pkg-contracts` de `v0.1.0-tracer.20` a `v0.1.0-tracer.21`. tracer.21 es aditivo (ficha técnica y proyección del histórico al bff); no toca ninguna ruta, esquema ni enum que `operacion` use. Solo `go.mod`/`go.sum`; sin cambio de código ni de comportamiento.

**Para quién:** alineación de versión de contrato con el resto del backend; sin efecto funcional en `operacion`.

**Cambios:**
- `go.mod`/`go.sum`: `api-client-go` `v0.1.0-tracer.20` → `v0.1.0-tracer.21`.

**Verificación:** `go build/vet ./...`, `go test ./...` (10 paquetes ok), `gofmt` limpio, `arch-test` (v0.1.1) PASS. Sin renombres de enum (§8 de git-workflow): el build quedó verde sin tocar constantes.

## 2026-10-28 — docs: corregir prosa stale del doc de `internal/consumidores`

**Resumen:** solo comentarios. El doc del paquete `internal/consumidores` decía "los dos consumidores durables V1 de operacion" y cerraba con "Scaffolding: sin consumidores cableados todavía", ambas afirmaciones falsas: hay **tres** consumidores cableados (`catalogo.actualizado`, `sesion.revocada` y `emergencia.nota_agregada`) y el de emergencia (E7, tracer.17, DEC-100) ya está integrado y verde. La prosa quedó atrás del código al cerrar E7.

**Para quién:** para quien lea el paquete y para el inventario de E7: el doc ya no contradice el código.

**Cambios:**
- `internal/consumidores/doc.go`: lista los tres consumidores (antes dos), añade `emergencia.nota_agregada` → histórico del viaje, y distingue los dos regímenes de idempotencia (en memoria para catálogo/revocación; durable por `evento_id` para la nota de emergencia). Se retira la línea "sin consumidores cableados todavía".

**Verificación:** `gofmt` limpio, `go vet ./...` y `go build ./...` sin cambios (solo comentarios). Sin cambio de comportamiento.

## 2026-10-27 — E6-T3: bitácora, auditoría y descarga en la superficie en proceso (ConsultasAPI)

**Resumen:** `ConsultasAPI` (la superficie síncrona que `bff` consume en proceso vía `core`) gana los tres métodos que su puerto `OperacionPort` ya exigía pero que solo existían como handlers HTTP: `ListarBitacora`, `ConsultarAuditoria` y `RegistrarDescargaViaje`. Sin ellos, `core` no podía cablear el adaptador en proceso `bff→operacion` contra un `bff` reciente (su puerto tiene seis métodos; la fachada exponía tres). Cierra esa brecha de integración de E6-T3.

**Para quién:** para `pf-svc-core`, que compone la descarga del expediente de UN viaje (E6-T3, ADR 27) en proceso: `bff` agota las páginas de bitácora y auditoría de `operacion` y le pide dejar el rastro de la descarga. El adaptador HTTP de esas rutas ya existía; faltaba la paridad en proceso (I3).

**Cambios:**
- `internal/auditoria/consulta.go` (nuevo): `ServicioConsulta.Consultar(ctx, viajeID, params)` — lee `auditoria.registro_auditoria` con el rol `op_auditoria` (que ya tiene `SELECT`), paginado por cursor keyset sobre `(ocurrido_en, id)`, orden cronológico. Mapea `modulo`→`entidad`, `viaje_id`→`entidad_id`, `actor_id`→`actor`, y extrae `de`/`a` del `detalle` JSONB cuando el registro fue una transición de estado (opcionales). El paquete `auditoria` tenía solo el interceptor de escritura; ahora tiene también la lectura.
- `operacion.go`: campo `auditoriaConsulta` en `Module` (construido en `New` sobre `p.Auditoria`); los tres métodos nuevos en `ConsultasAPI` + impl. `ListarBitacora` y `RegistrarDescargaViaje` delegan en los MISMOS casos de uso que los handlers HTTP (`m.bitacora`, `m.descargas`), con el actor de la descarga sacado de los claims del ctx (I3, paridad con el handler). `ConsultarAuditoria` delega en el servicio nuevo.
- `consultas_test.go`: el interface local `puertoOperacionBFF` (que fija la forma contra el puerto del `bff` en compilación) gana los tres métodos.
- `internal/auditoria/consulta_integration_test.go` (nuevo): orden+mapeo (incluido `de`/`a` del detalle), paginación por cursor (51→50+1), página vacía. Verde contra Postgres real.

**Verificación:** `go build/vet ./...`, `go test ./...` con DB (serializado por advisory lock), `arch-test` (sin aristas nuevas: `ConsultarAuditoria` lee del pool propio `op_auditoria`, no cruza a otro servicio) y `go build ./cmd/api` (I5). `SELECT` sobre `registro_auditoria` ya lo tenía `op_auditoria` (0002_grants): no toca migraciones ni grants.

## 2026-10-27 — tracer.20: `estado` en la respuesta de asignación/reasignación (E8-T11)

**Resumen:** se sube el pin de `pf-pkg-contracts` de `v0.1.0-tracer.17` a `v0.1.0-tracer.20` y se rellena el campo `estado`, nuevo requerido en `Asignacion`, en las dos respuestas que lo construyen. El contrato de tracer.20 añade `Asignacion.estado` (referencia a `EstadoViaje`) para que el consumidor afirme el estado en el dato en vez de inferirlo del éxito de la operación (DEC-101). Aditivo: la respuesta de `asignarRecursos` ya era `200`.

**Para quién:** para `bff` y el panel interno (E8-T11), que al poblar el selector y asignar un viaje necesitan afirmar `ASIGNADO` sin inferirlo. Sin este relleno el pin compila pero emite `"estado":""` en runtime, violando el contrato.

**Cambios:**
- `go.mod`/`go.sum`: `api-client-go` de `v0.1.0-tracer.17` a `v0.1.0-tracer.20`. Sin renombrados de enum que afecten el código (se verificó con `go build`/`go vet`).
- `internal/asignacion/servicio.go`: la respuesta de `Asignar` fija `Estado: ASIGNADO` (la tx acaba de transicionar APROBADO→ASIGNADO en la misma transacción); la de `Reasignar` fija el estado actual ya cargado (`EstadoViaje(estado)`), porque la reasignación no transiciona.
- `internal/asignacion/servicio_integration_test.go`: `TestAsignarEscolta` y `TestReasignarEscolta` afirman ahora `out.Estado == ASIGNADO`.



**Resumen:** se sube el pin de `pf-pkg-contracts` de `v0.1.0-tracer.10` a `v0.1.0-tracer.16` y se implementa lo que `operacion` debe exponer para cerrar las dos brechas del sprint. **Parte A (AI27-59):** la lectura del viaje expone ahora las incidencias abiertas con su `tipo_interno`, para que `bff` componga la categoría curada del cliente (DEC-006). **Parte B (AI27-80):** el comando `registrarDescargaViaje` deja el rastro de auditoría de la descarga del expediente, escrito por `operacion` con el rol dueño `op_auditoria` vía el interceptor, append-only. No se tocó `pf-pkg-contracts`.

**Para quién:** para `bff`, que quedaba bloqueado en ambas pantallas hasta el contrato: AI27-59 (vista curada de incidencia del cliente, que mapea `tipo_interno` → categoría) y AI27-80 (descarga del expediente, cuyo rastro de auditoría lo escribe `operacion` en su transacción, no `bff`).

**Pin (PASO 0):**
- `go.mod`/`go.sum`: `api-client-go` de `v0.1.0-tracer.10` a `v0.1.0-tracer.16`. El salto renombró los enums de `Incidencia.Estado` (`EnAtencion`/`Resuelta` → `IncidenciaEstadoEnAtencion`/`IncidenciaEstadoResuelta`), que `internal/viajes/incidencia.go` y su test ya usaban; se actualizaron las referencias. El contrato agregó además `ViajeDetalle.incidencias_activas []IncidenciaActiva` (opcional, aditivo) y el `operationId` `registrarDescargaViaje`.

**Parte A — incidencias con `tipo_interno` en la lectura del viaje (AI27-59):**
- `internal/viajes/servicio.go`: nuevo helper `incidenciasAbiertas(ctx, tx, viajeID)` que lee `id, tipo_interno, abierta_en` de `viajes.condicion_viaje WHERE tipo='INCIDENCIA' AND cerrada_en IS NULL` y devuelve `[]operclient.IncidenciaActiva` con `estado = en_atencion` (una incidencia en la lista está abierta por definición), nunca `nil` (lista vacía como forma estable). `Obtener` rellena el nuevo `ViajeDetalle.IncidenciasActivas` sin tocar `CondicionesActivas` (dimensión aditiva: la misma incidencia abierta aparece en ambas). El dato ya estaba en la base (AI27-14, `op_viajes` ya tiene SELECT sobre esa tabla): no hay captura nueva ni cambio de permisos. Fluye a `bff` por `ObtenerViaje` (`ConsultasAPI`), sin endpoint nuevo.
- `internal/viajes/incidencia_integration_test.go`: nuevo `TestIncidenciasActivasExponeTipoInterno` (sin incidencias → lista vacía; tras abrir → `tipo_interno`/`id`/`estado` correctos y coexistencia con `CondicionesActivas`; tras resolver → desaparece de la lista).

**Parte B — `registrarDescargaViaje` deja el rastro de auditoría (AI27-80):**
- `internal/descargas/servicio.go` (nuevo): `Servicio.Registrar(ctx, viajeID, actorID)` con DOS pools, uno por rol (I1): lee el viaje con `op_viajes` (SELECT sobre su propio esquema; da el `404` y arma el `Viaje` de la respuesta) y escribe EXACTAMENTE un registro en `auditoria.registro_auditoria` con el rol dueño `op_auditoria` vía `auditoria.Interceptar` DENTRO de una transacción (acción `descarga_expediente`, actor = `claims.Subject`, viaje = `{id}`, momento = `now()`). Un viaje inexistente da `404` y NO escribe registro. **No se otorga GRANT de escritura a `op_viajes` ni se abre una segunda excepción de GRANT cruzado** (la única es la de `op_asignacion`, ADR 31/33): el camino es el rol dueño `op_auditoria`, que tiene `INSERT` por diseño; sin ADR. Append-only: el esquema no otorga `UPDATE`/`DELETE` a nadie.
- `operacion.go`: se construye `descargas.NewServicio(p.Viajes, p.Auditoria)` en `New` (el pool `op_auditoria`, antes sin uso en ningún caso de uso, ahora alimenta este comando); se monta `POST /api/v1/viajes/{id}/descargas` bajo `protegido` y se agrega `handleRegistrarDescarga`, que lee `{id}` con `r.PathValue` y el actor de `auth.ClaimsFromContext(ctx).Subject`, y responde `200` con el `Viaje`.
- `internal/descargas/servicio_integration_test.go` (nuevo): una llamada escribe exactamente un registro con actor/viaje/acción/momento y devuelve el `Viaje`; viaje inexistente → `404` sin registro; append-only verificado al nivel del GRANT (`UPDATE`/`DELETE` con `op_auditoria` fallan y el registro queda intacto).

**No se tocó el contrato** (`pf-pkg-contracts`). Las formas `IncidenciaActiva`, `ViajeDetalle.incidencias_activas` y `registrarDescargaViaje` ya vienen generadas en `tracer.16`.

**Verificado:** `go build ./...`, `go vet ./...` y `go test ./...` en verde (todos los paquetes pasan; los tests de integración se saltan sin `OPERACION_TEST_DB`).

**Archivos modificados:**
- `go.mod`, `go.sum`
- `internal/viajes/servicio.go`
- `internal/viajes/incidencia.go`
- `internal/viajes/incidencia_integration_test.go`
- `internal/descargas/servicio.go` (nuevo)
- `internal/descargas/servicio_integration_test.go` (nuevo)
- `operacion.go`

## 2026:10:21 — E1-T6 (AI27-14): incidencias y estadías como condiciones ortogonales

**Resumen:** se implementan las dos CONDICIONES ORTOGONALES al progreso del viaje (§C.2, P15): incidencias y estadías. Abrir o cerrar cualquiera de ellas NO cambia `viaje.estado` —son dimensiones ortogonales, no estados—. Un viaje puede tener a la vez una incidencia abierta y una estadía abierta. La incidencia reutiliza `viajes.condicion_viaje` (que AI27-16 ya lee para el cierre anticipado); la estadía estrena su propia tabla `viajes.estadia`. Ambos casos de uso viven en el módulo `viajes` (rol `op_viajes`), que ya es dueño de `condicion_viaje` y del outbox único de `viaje.*`.

**Para quién:** para `bff` y los paneles internos que abren/resuelven incidencias y registran/cierran estadías; para `mensajeria`/`reportes` (consumidores de `viaje.condicion_abierta`/`viaje.condicion_cerrada`); y para AI27-16, cuyo cierre anticipado lee la condición `INCIDENCIA` que este ticket abre y cierra.

**Incidencias:**
- `internal/viajes/incidencia.go` (nuevo): `AbrirIncidencia` inserta la condición `INCIDENCIA` en `viajes.condicion_viaje` (`cerrada_en` NULL) con su detalle (`tipo_interno`, `descripcion`) y publica `viaje.condicion_abierta` por el outbox de `viajes`, todo en UNA transacción (P17). NO cambia `viaje.estado`. Pueden abrir `operador`, `supervisor`, `administrador`; `reaccion` NO (DEC-028) ni el cliente. Dos `INCIDENCIA` abiertas del mismo viaje las impide el índice único parcial `una_condicion_abierta_por_tipo`; la violación 23505 se traduce a **Conflicto (409)**, nunca a un 500. `ResolverIncidencia` cierra la condición (`cerrada_en` + `resuelta_en` derivado) y publica `viaje.condicion_cerrada`, en su tx; SOLO `supervisor` o `administrador` (un operador que abrió no puede resolver: rechazo por rol). El `estado` del contrato (`en_atencion`/`resuelta`) se DERIVA de `cerrada_en`, no se persiste.
- `migrations/viajes/0004_incidencia_estadia.sql` (nuevo): `ALTER TABLE viajes.condicion_viaje ADD COLUMN tipo_interno, descripcion`. Los GRANT de `condicion_viaje` (`SELECT, INSERT, UPDATE` para `op_viajes`) ya estaban en `0002_grants`; agregar columnas no los cambia.

**Estadías (DEC-038):**
- `internal/viajes/estadia.go` (nuevo): `AbrirEstadia` fija `inicio = ahora` y deja `cierre` NULL, sin tocar `viaje.estado`; valida `motivo` y `eje_autorizacion` contra sus catálogos cerrados. `CerrarEstadia` (cuerpo vacío) fija `cierre = ahora`. `ListarEstadias` devuelve las estadías en orden de ocurrencia con cursor keyset sobre `(inicio, id)`. `CerrarEstadiaActivaPorReinicio` cierra la estadía activa (efecto del "reinicio de viaje", DEC-013) SIN ser transición de estado; idempotente.
- Tabla `viajes.estadia (id, viaje_id, motivo, eje_autorizacion, inicio, cierre)` en `0004`, con `GRANT SELECT, INSERT, UPDATE TO op_viajes` (declarado explícito porque `0002_grants` revocó los defaults). **PROHIBIDO y cumplido:** NO hay columna/duración persistida, ni campo/bandera `prolongada`, ni umbral o parámetro. La DURACIÓN se DERIVA de `(inicio, cierre)` en la lectura.

**Handlers y rutas (`operacion.go`):** `POST /incidencias`, `PATCH /incidencias/{iid}`, `POST /estadias`, `PATCH /estadias/{eid}`, `GET /estadias`, todas bajo el middleware `protegido`. Leen `id/iid/eid` con `r.PathValue` y el rol/actor de los claims. Los casos de uso son métodos del `viajes.Servicio` ya construido en `New` con el pool `op_viajes`: no se añade un servicio nuevo (la condición, su detalle y el outbox viven todos en el esquema `viajes`).

**Tests de integración:**
- `internal/viajes/incidencia_integration_test.go` (nuevo): abrir no cambia `viaje.estado` (se lee antes/después) y publica `viaje.condicion_abierta`; `reaccion` no puede abrir (DEC-028); operador no puede resolver (rechazo por rol) y supervisor sí (cierra + `viaje.condicion_cerrada`); dos incidencias abiertas → Conflicto por el índice; coexistencia incidencia + estadía; `tipo_interno` obligatorio.
- `internal/viajes/estadia_integration_test.go` (nuevo): abrir no cambia estado; duración derivable de `(inicio, cierre)` sin capturarla; **NO existe** ninguna columna `prolongada`/`duracion`/umbral (verificado contra `information_schema.columns`); el reinicio cierra la estadía activa (idempotente); motivo/eje inválidos rechazados.
- `internal/viajes/servicio_integration_test.go`: el `TRUNCATE` de `prepara` ahora incluye `viajes.estadia`.

**No se tocó el contrato** (`pf-pkg-contracts`), ni el pin (sigue `v0.1.0-tracer.10`). Las formas `Incidencia`/`IncidenciaEntrada`/`ResolucionIncidenciaEntrada`/`Estadia`/`EstadiaEntrada`/`CierreEstadiaEntrada`/`PaginaEstadias` ya estaban generadas.

**Verificado:** `go build ./...`, `go vet ./...`, `go test ./...` en verde.
**Archivos modificados:**
- `migrations/viajes/0004_incidencia_estadia.sql` (nuevo)
- `internal/viajes/incidencia.go` (nuevo)
- `internal/viajes/estadia.go` (nuevo)
- `internal/viajes/incidencia_integration_test.go` (nuevo)
- `internal/viajes/estadia_integration_test.go` (nuevo)
- `internal/viajes/servicio_integration_test.go`
- `operacion.go`

## 2026:10:20 — E1-T8 (AI27-16): cierre del servicio

**Resumen:** se implementa el cierre del viaje: se reemplazan las tres guardas diferidas de cierre (`EN_DESTINO`/`EN_DESCARGA`/`EN_TRANSITO → CERRADO`) por lógica real. El cierre exige un motivo del catálogo `normal | por_incidencia | bitacora`. El cierre normal (tras la última parada) es válido desde `EN_DESTINO`/`EN_DESCARGA`; el cierre anticipado (desde `EN_TRANSITO`) solo con motivo `por_incidencia`, solo por un rol operador interno autorizado (`jefe_operativo`/`administrador`, DEC-060 #1) y solo con una condición `INCIDENCIA` abierta (DEC-020 #6). Al cerrar se publica `viaje.cerrado` con el motivo en el payload, en la misma tx (P17), para que `mensajeria` decida la ventana de la conversación (3 días / 6 meses, DEC-030/041) sin volver a llamar a `operacion`.

**Para quién:** para `mensajeria` y `reportes` (consumidores de `viaje.cerrado`), para el panel del jefe operativo (E6-HU-033) y para `bff`, que exponen el cierre. Antes la arista a `CERRADO` devolvía 409 "no soportado todavía".

**Cambios:**
- `internal/viajes/transicion.go`: `Transicionar` ahora recibe el `rol` del actor (lo exige la guarda del cierre). Se quitan las tres guardas `guardaDiferida` de cierre del mapa `guardas`; el cierre se valida en `validarCierre` (dentro de la misma tx, porque necesita leer la base y el rol, lo que no cabe en la firma de una `guarda` pura). Se añade `hayIncidenciaAbierta` (lee `viajes.condicion_viaje`, `tipo='INCIDENCIA' AND cerrada_en IS NULL`). Al transicionar a `CERRADO` se publica `viaje.cerrado` (motivo en payload) además del `viaje.estado_cambiado` genérico.
- `operacion.go`: `handleTransicionar` lee `claims.Rol` del contexto y lo pasa a `Transicionar` (mismo patrón que `handleAsignar` con `claims.Subject`).
- `internal/viajes/transicion_integration_test.go`: se actualizan las llamadas existentes a la nueva firma de `Transicionar`.
- `internal/viajes/cierre_integration_test.go` (nuevo): cierre normal tras la última parada (publica `viaje.cerrado` con motivo); anticipado por incidencia por operador OK; mismo intento por un cliente rechazado; anticipado sin incidencia rechazado; cerrar sin motivo rechazado; y verificación de que `viaje.cerrado` lleva el motivo en el payload (`payload->>'motivo_cierre'`), legible por el consumidor sin llamar a `operacion`.

**Brecha de contrato reportada (no resuelta aquí):** `TransicionEntrada` no tiene un campo `motivo_cierre` con el catálogo `normal|por_incidencia|bitacora`; solo tiene `causa` (texto libre). Por instrucción del ticket NO se tocó el contrato. Como puente, el motivo de cierre se lee de `causa` cuando `a_estado = CERRADO` y se valida en el servicio. Detalle y propuesta en `.scratch/e1-t8-cierre-viaje/brecha-motivo-de-cierre.md`.

**Aproximación documentada (pendiente de Producto):** "última parada" se aproxima por el estado de origen (`EN_DESTINO`/`EN_DESCARGA`). No existe un puntero de parada actual en el esquema y la condición exacta de "listo para cerrar" no está fijada en las fuentes (E6-HU-033); no se verifica que sea literalmente la última parada de la ruta.

**Coordinación con AI27-14 (E1-T6):** ambos usan `viajes.condicion_viaje` para la incidencia abierta; el cierre anticipado la lee como precondición, E1-T6 la abre y la cierra.

**Verificado:** `go build ./...`, `go vet ./...`, `go test ./...` en verde.

**Archivos modificados:**
- `internal/viajes/transicion.go`
- `operacion.go`
- `internal/viajes/transicion_integration_test.go`
- `internal/viajes/cierre_integration_test.go` (nuevo)

## 2026:10:20

**Resumen:** E1-T5 (AI27-13): caso de uso de bitácora del viaje en `operacion`. Registrar una entrada y listar las entradas de un viaje en orden cronológico `(viaje_id, creado_en)`. La bitácora es append-only: no hay edición ni borrado de entradas; una corrección es una entrada nueva. Consume la superficie de bitácora ya contratada en `pf-pkg-contracts` (disponible desde tracer.10).

**Para quién:** para `bff` y los paneles que registran y leen la bitácora de un viaje. Antes `internal/bitacora` era solo un stub (`doc.go`); ahora expone el caso de uso y sus rutas HTTP.

**Cambios:**
- `internal/bitacora/servicio.go` (nuevo): `Servicio` con `RegistrarEntrada` y `ListarBitacora`, mismo patrón que `viajes`/`asignacion` (`Servicio{tx BeginTx}`, `NewServicio`, `tx.Begin → defer Rollback → validar → exec → Commit`). `RegistrarEntrada` hace un INSERT append-only y exige texto no vacío. `ListarBitacora` lee en orden cronológico (más antiguas primero) con paginación por cursor keyset. El id público del contrato (UUID) se deriva como UUIDv5 determinista del correlativo interno (`BIGSERIAL`): estable entre registrar y listar y opaco, sin tocar el contrato ni agregar columnas.
- `internal/bitacora/cursor.go` (nuevo): cursor opaco base64 sobre `(creado_en, correlativo)`.
- `operacion.go`: handlers `handleRegistrarBitacora` y `handleListarBitacora`, rutas `POST` y `GET /api/v1/viajes/{id}/bitacora` protegidas, y construcción del servicio en `New` con el pool `p.Bitacora`.
- `internal/bitacora/servicio_integration_test.go`, `bitacora_rutas_test.go` (tests): registrar y listar en orden con id estable y filtro por viaje; texto obligatorio; append-only verificado al nivel del GRANT (UPDATE/DELETE con `op_bitacora` fallan); la ruta solo acepta POST y GET (DELETE → 405, `Allow` sin PUT/PATCH/DELETE).

**Decisión reportada (no resuelta por código):** la bitácora NO audita en V1. El interceptor de auditoría (P3) escribe en el esquema `auditoria`, pero la única excepción de GRANT cruzado del sistema es `op_asignacion` (operacion.md §(e), ADR 18 §4); dar a `op_bitacora` acceso a `auditoria` sería una segunda excepción prohibida sin ADR. Queda consistente con `viajes`, que tampoco audita hoy. Si P3 exige auditar la bitácora en su transacción, es una decisión de arquitectura que debe ampliar la excepción por ADR.

**Verificado:** `go build ./...`, `go vet ./...`, `go test ./...` en verde.

**Archivos modificados:**
- `operacion.go`
- `internal/bitacora/servicio.go` (nuevo)
- `internal/bitacora/cursor.go` (nuevo)
- `internal/bitacora/servicio_integration_test.go` (nuevo)
- `bitacora_rutas_test.go` (nuevo)

## 2026:10:19

**Resumen:** Se sube el pin de `pf-pkg-contracts` de `v0.1.0-tracer.4` a `v0.1.0-tracer.10`. El salto es 100% aditivo en los clientes generados que `operacion` consume (sin líneas eliminadas ni cambios de firma entre las dos olas), así que no toca ningún caso de uso, handler ni tipo existente. Pone al día el contrato que `operacion` resuelve, que iba siete olas atrás del vivo; deja el cliente con las superficies de bitácora/auditoría ya contratadas disponibles para cuando E1-T5/E6-T3 (otro dueño) las consuman. No implementa ninguna de esas operaciones: solo actualiza el pin.

**Para quién:** para quien construya bitácora (E1-T5, AI27-13) y la descarga (E6-T3, AI27-80) sobre `operacion`: el cliente generado deja de estar atrás del contrato.

**Cambios:**
- `go.mod`/`go.sum`: `api-client-go` a `v0.1.0-tracer.10`.

**Verificado:** `go build`/`vet` en verde, `gofmt` limpio, `go test ./...` en verde (incl. integración contra Postgres local: asignación atómica y viajes), `arch-test@v0.1.1 OK`.

## 2026:10:15 (hora local)

**Resumen:** E5-T5 (AI27-77), lado consumidor en `operacion`: una caché en proceso de aptitud detrás del puerto `AptitudRecursos`, invalidada por el evento `catalogo.actualizado` que publica `catalogos`. Es la mitad consumidora de E5-T5; el productor ya emitía el evento desde E5-T1..T4. Alcance acotado a `operacion` (único consumidor que nombran el proto `catalogo.proto` y `contracts/events/INVENTARIO.md`); `mensajeria`/`bff`/`reportes` quedan como tickets hermanos.

**Para quién:** para el caso de uso de armado/asignación de `operacion`, que lee aptitud de `catalogos`. Antes cada lectura pegaba HTTP a `catalogos` (adaptador `AptitudRecursosHTTP`), sin caché ni invalidación. Ahora, cuando hay bus, esas lecturas se sirven de una caché en proceso con techo de obsolescencia por TTL e invalidación por evento.

**Cambios:**
- `internal/catalogoscache/aptitud.go` (nuevo): `CacheAptitud` decora `AptitudRecursos` (interfaz local, para no importar la raíz y evitar un ciclo). Clave `{entidad, recurso, cliente}`. TTL corto como techo de obsolescencia (default 30 s), reloj inyectable. Un fallo del subyacente NO se cachea y se propaga como degradado: la aptitud es **informativa** (DEC-055), el caso de uso lo traduce a "aptitud desconocida" y la asignación procede; la caché nunca convierte el fallo en rechazo. `Invalidar(entidad, recurso)` borra la entrada (idempotente, P13).
- `internal/consumidores/catalogo.go` (nuevo): `ConsumidorCatalogo` procesa `catalogo.actualizado`, deduplica por `evento_id` **en memoria** (ADR 34 / DEC-067: sin tabla `inbox_evento`, porque el efecto es en memoria) e invalida la entrada de caché. Reentregar el mismo evento invalida una sola vez (P13). Payload ilegible o metadato incompleto se acusa sin invalidar (no reintentable; tolerable porque la aptitud es informativa).
- `operacion.go`: `Deps` gana `Subscriber bus.Subscriber`. Cuando hay `Subscriber` y un `Aptitud` que envolver, `New` envuelve el puerto con la caché (misma instancia que invalida el consumidor, por construcción) y arranca el consumidor durable `operacion-catalogos`, suscrito a `catalogo.actualizado` sobre la superficie amplia; `Workers()` lo expone. Sin `Subscriber` (standalone sin bus) no se cachea: sin evento que invalide, una caché solo acumularía obsolescencia.
- `internal/catalogoscache/aptitud_test.go`, `internal/consumidores/catalogo_test.go`, `internal/consumidores/catalogo_e2e_test.go`, `workers_test.go` (tests): hit dentro del TTL / TTL como techo con broker caído / error no cacheado y propagado (DEC-055) / invalidación por evento / idempotencia P13; invalidación de **extremo a extremo** con `bus/memory` real; cableado del worker en `Module` con y sin `Subscriber`.

**Brecha / nota de contrato (C10):** el proto `CatalogoActualizado` (tracer.8) lleva `entidad` + `entidad_id` + `actualizado_en`, **sin campo `version`**. La versión viaja en el sobre de dominio (`bus.Sobre.Version`); este consumidor invalida de forma incondicional y no la necesita. Alinear el payload queda diferido a cuando el contrato agregue el campo.

**Contradicción reportada (no decidida por código):** el documento `docs/historias-tecnicas/E5-administracion-catalogos.md §E5-T5` dice que la aptitud **falla cerrado**; el ticket AI27-77 y DEC-055 dicen **informativa**. Se implementó **informativa** por decisión de Product (DEC-055, coherente con E5-T1/T2). El documento de historias técnicas quedó desactualizado y debe reconciliarse.

**Verificado:** `go build ./...`, `go vet ./...`, `go test ./...` (todo verde, incluidos los tests de `Workers()` previos, intactos).

**Archivos modificados:**
- `operacion.go`
- `workers_test.go`
- `internal/catalogoscache/aptitud.go` (nuevo)
- `internal/catalogoscache/aptitud_test.go` (nuevo)
- `internal/consumidores/catalogo.go` (nuevo)
- `internal/consumidores/catalogo_test.go` (nuevo)
- `internal/consumidores/catalogo_e2e_test.go` (nuevo)

## 2026:10:07 17:15

**Resumen:** Se amplía `operacion.Consultas()` a los tres métodos que `bff` consume (`CrearViaje`, `ListarViajes`, `ObtenerViaje`), con la forma exacta de `bff.OperacionPort`. Brecha detectada al cablear core: la fachada entrante solo exponía `ObtenerViaje` y devolvía `*Viaje`, no `*ViajeDetalle`; sin los tres, core no podía construir el adaptador en proceso `bff → operacion`.

**Para quién:** para `core`, que compone bff sobre operacion. Antes `bff.New(...)` no se podía cablear porque su puerto `Operacion` no tenía implementación posible.

**Cambios:**
- `operacion.go`: `ConsultasAPI` pasa de un método a tres (`CrearViaje`, `ListarViajes`, `ObtenerViaje`). `ObtenerViaje` ahora devuelve `*ViajeDetalle` (no `*Viaje`): bff compone los hitos a partir del detalle, que incluye las condiciones activas (E2-T2/E2-T3). Las escrituras internas (transición, asignación) no entran: no son arista de bff (bff.md (f)).
- `consultas_test.go` (nuevo): prueba de conformación de superficie. Replica la firma de `bff.OperacionPort` (operacion no puede importar bff) y afirma que `ConsultasAPI` la satisface.

**Alcance / brecha reportada:** el servicio de dominio sigue siendo scaffold; los tres métodos devuelven "no implementado" en runtime. La fachada fija la forma tipada para que core cablee el adaptador con paridad I3, no entrega la lógica de viajes.

**Verificado:** gofmt limpio, `go vet ./...`, `go build ./...`, `go test ./...`, build `-mod=readonly`, arch-test@v0.1.1 OK.

**Archivos modificados:**
- `operacion.go`
- `consultas_test.go` (nuevo)

## 2026:10:07 16:25

**Resumen:** Se exporta `PresupuestoRevocacion` para la arista restringida a `identidad`, por la misma obligación I3 que `PresupuestoAptitud`. Brecha detectada al cablear el prompt 09: el adaptador EN PROCESO de `pf-svc-core` para la revocación no tenía de dónde leer el presupuesto, porque el consumidor no lo exportaba.

**Cambios:**
- `ports.go`: se agrega `PresupuestoRevocacion` (`2 * time.Second`) exportado, junto al puerto `Revocacion`. `core` lo lee de aquí para el adaptador en proceso de revocación, en vez de duplicar el número (I3, ADR 17). El comentario distingue este presupuesto (una llamada puntual) del umbral de frescura del canal (15 s / 30 s, ADR 26), que es independiente.

**Verificado:** gofmt limpio, `go vet ./...`, `go build ./...`, `go test ./...`, build `-mod=readonly`, arch-test@v0.1.1 OK.

**Archivos modificados:**
- `ports.go`

## 2026:10:05 (hora local)

**Resumen:** Se exporta el presupuesto de tiempo de la arista a `catalogos` para que el adaptador EN PROCESO de `pf-svc-core` pueda leer el mismo valor (I3). Brecha detectada al cablear el prompt 09: el presupuesto estaba como `const` privada dentro de `adapters/http`, inalcanzable para `core`.

**Cambios:**
- `ports.go`: se agrega `PresupuestoAptitud` (`2 * time.Second`) exportado, junto al puerto `AptitudRecursos` que gobierna. La obligación I3 (ADR 17) exige que el adaptador HTTP de este repo y el en proceso de `core` usen EXACTAMENTE el mismo valor; `core` lo lee de aquí en vez de duplicar el número.
- `adapters/http/aptitud_recursos.go`: se elimina la `const presupuestoAptitud` privada y los dos `context.WithTimeout` pasan a usar `operacion.PresupuestoAptitud`. Se retira el import de `time`, ya innecesario en el adaptador HTTP.

**Verificado:** gofmt limpio, `go vet ./...`, `go build ./...`, `go test ./...`, build `-mod=readonly`, arch-test OK.

**Archivos modificados:**
- `ports.go`
- `adapters/http/aptitud_recursos.go`

## 2026:10:06 15:30

**Resumen:** Se aplicaron al scaffold las decisiones de arquitectura ADR 33/34/35 (DEC-066/067/068), que resuelven tres huecos que el esqueleto inicial había dejado abiertos.

**Cambios:**
- **ADR 33 (roster en esquema propio):** se agregó `migrations/roster/0001_init.sql` (esquema `roster` + rol `op_roster`, tablas `unidad` y `unidad_custodio`). `operacion` pasa a **cinco** esquemas/roles. La excepción de GRANT de `op_asignacion` se extiende con `USAGE` de solo lectura sobre `roster`. Se agregó el pool `Roster` a `Pools`, el quinto pool y check de readiness a `cmd/api`, y se amplió el embed de `migrations.go` con el orden de aplicación (roster antes de asignacion).
- **ADR 34 (idempotencia en memoria):** `internal/consumidores/doc.go` ahora declara dedup por `evento_id` en memoria y elimina el pendiente de ubicación de `inbox_evento`; no se crea tabla de inbox para los dos consumidores (efecto en memoria, ADR 26).
- **ADR 35 (outbox único por agregado):** se eliminó `asignacion.outbox`; todos los `viaje.*` salen de `viajes.outbox`, donde `asignacion` escribe `viaje.asignado`/`reasignado` vía la excepción de GRANT. Se actualizaron los comentarios de las migraciones de `viajes` y `asignacion`, el doc de `internal/asignacion` y el `Workers()` de `operacion.go`.
- README: "cuatro esquemas" → cinco; sección de decisiones resueltas (antes "pendientes que no se infieren"); `DB_ROSTER_URL` en el ejemplo standalone.

**Verificado:** build `-mod=readonly`, vet, test (interceptor P3), build de `cmd/api`, arch-test OK, gofmt limpio.

**Nota:** los ADR y las entradas de decision-log (DEC-066/067/068) viven en el workspace de producto (`docs/adr/0033..0035`, `.kiro/steering/decision-log.md`), no en este repo.

**Archivos modificados:**
- `migrations/roster/0001_init.sql` (nuevo)
- `migrations/asignacion/0001_init.sql`
- `migrations/viajes/0001_init.sql`
- `migrations/migrations.go`
- `operacion.go`
- `internal/consumidores/doc.go`
- `internal/asignacion/doc.go`
- `cmd/api/main.go`
- `README.md`

## 2026:10:06 14:01

**Resumen:** Esqueleto inicial del módulo `operacion` (prompt 04, ADR 31, DEC-050). Dominio; cuatro esquemas bajo una transacción. Sin lógica de negocio real todavía. Contrato fijado en `pf-pkg-contracts` v0.1.0-tracer.3.

**Cambios:**
- `go.mod`: requiere solo `pf-pkg-contracts/api-client-go` v0.1.0-tracer.3 y `pf-pkg-platform-go` v0.1.0; ningún otro `pf-svc-*`. Sin `replace` ni `go.work`.
- `operacion.go`: superficie pública `New(Pools, Deps)`, `Routes`, `Workers`, `Consultas()`. `Pools` con los cuatro pools por rol; `Deps` con `AptitudRecursos` y `Revocacion`.
- `ports.go`: puerto `AptitudRecursos` hacia catalogos (solo las operaciones que existen en el contrato: aptitud de unidad y custodio, informativa, DEC-055) y puerto `Revocacion` restringido a identidad (DEC-051).
- Migraciones: cuatro esquemas y roles (`op_viajes`, `op_asignacion`, `op_bitacora`, `op_auditoria`); la **única excepción de GRANT cruzado** (`op_asignacion` sobre los cuatro esquemas, nunca catalogos); `btree_gist` y `reserva_recurso` con `EXCLUDE USING gist (unidad_id, ventana)`; `viaje.estado` restringido por constraint a los 13 tokens del enum; `condicion_viaje` con índice único parcial (INCIDENCIA/SIN_SENAL como condiciones, no estados); outbox en `viajes` y `asignacion` (no en bitacora/auditoria).
- `internal/auditoria/interceptor.go`: auditoría como interceptor en la misma transacción (no cliente omitible), con prueba de que un fallo antes del commit no deja ni cambio ni registro (P3).
- `adapters/http/aptitud_recursos.go`: adaptador HTTP del puerto con el cliente generado de catalogos; el adaptador en proceso vive en `pf-svc-core`.
- Sub-módulos `viajes`, `asignacion`, `bitacora`, `consumidores` (doc + alcance).
- `cmd/api`: arranque standalone (I5) con los cuatro pools y health/ready.
- CI y `tools.go` (fija deps del arch-test, que verifica las aristas `operacion → catalogos` e `operacion → identidad`).
- Brechas de contrato reportadas (ola 1 / tracer.4): C3 (átomo vehículo aún `Unidad` de ADR 24), asignación por escolta, eventos con escolta, `obtenerUnidad/obtenerCustodio` por id, `PATCH /eta` sin `stale`, y la guarda/409 por aptitud que NO se implementan (DEC-055).

**Pendientes que no se infieren:** ubicación del roster de unidades y del `inbox_evento` de cada consumidor (ADR 29/31 no las fijan); orden por agregado con dos outbox (observación para el Lead).

**Archivos modificados:**
- `go.mod`, `go.sum`, `.gitignore`
- `operacion.go`, `ports.go`, `errores.go`, `tools.go`, `README.md`
- `migrations/viajes/0001_init.sql`
- `migrations/asignacion/0001_init.sql`
- `migrations/bitacora/0001_init.sql`
- `migrations/auditoria/0001_init.sql`
- `migrations/migrations.go`
- `internal/auditoria/interceptor.go`, `internal/auditoria/interceptor_test.go`
- `internal/viajes/doc.go`, `internal/asignacion/doc.go`, `internal/bitacora/doc.go`, `internal/consumidores/doc.go`
- `adapters/http/aptitud_recursos.go`
- `cmd/api/main.go`
- `.github/workflows/ci.yml`

## 2026:10:06 12:55

**Resumen:** Se agregó la plantilla de Pull Request del backend, adaptada al stack Go de AI27.

**Cambios:**
- Se agregó `.github/pull_request_template.md` con secciones de invariantes de arquitectura (I1-I5, contrato primero), base de datos, eventos/bus, verificación (go build/vet/test, arch-test, gofmt), CHANGELOG y checklist de convenciones.

**Archivos modificados:**
- `.github/pull_request_template.md`

## 2026:10:06 12:48

**Resumen:** Se agregó la regla de steering de CHANGELOG y este archivo, antes de que el repo tenga código, para que la convención esté vigente desde el inicio.

**Cambios:**
- Se agregó `.kiro/steering/changelog.md` (`inclusion: always`): toda modificación del repo debe registrarse aquí, en español, con marca de tiempo, resumen, cambios y archivos modificados.
- Se creó `CHANGELOG.md`.

**Archivos modificados:**
- `.kiro/steering/changelog.md`
- `CHANGELOG.md`
