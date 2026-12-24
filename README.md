# pf-svc-operacion

Módulo `operacion` de AI27: dueño del progreso de un viaje —su creación, su
máquina de estados, su asignación de recursos, su bitácora y su auditoría
probatoria— dentro de **una sola frontera transaccional indivisible**. Además
es dueño del roster de `unidades` (ADR 31 §5) y de la `solicitud` previa al
viaje (módulo `solicitudes`). Capa de dominio; vive dentro del
deployable `core`.

Estado: V1 implementada y V2 en curso. Incluye el módulo `solicitudes` (cotización,
pago y aprobación previos al viaje, ADR 38 y 39) y la condición `SIN_SENAL` desde
los eventos de `procesamiento` (DEC-166). Contrato fijado en `pf-pkg-contracts`
`v0.1.0-tracer.60` y plantilla `pf-pkg-platform-go` `v0.1.18` (ver `go.mod`).

## Seis esquemas, seis roles, una transacción

`operacion` es el único servicio con seis esquemas (`viajes`, `asignacion`,
`bitacora`, `auditoria`, `roster`, `solicitudes`) y seis roles (`op_viajes`,
`op_asignacion`, `op_bitacora`, `op_auditoria`, `op_roster`, `op_solicitudes`),
cada uno con su pool. Comparten la
**transacción**, no el acoplamiento: la asignación muta la reserva, el estado del
viaje y la auditoría en una sola operación de negocio (ADR 31; P2). Repartirla
entre servicios la convierte en sagas que sobrevenden.

El `roster` de `unidades` (composición vehículo+custodios y disponibilidad,
administrado por el `Jefe Operativo`) vive en su propio esquema (ADR 33): es
dato que cambia poco y tiene su propia administración, separado del libro
caliente de reservas (`asignacion`) y del agregado del viaje (`viajes`).

**Hay dos excepciones de GRANT cruzado en el sistema entero.** `op_asignacion`
recibe `USAGE` sobre los otros esquemas de `operacion` —`viajes`, `bitacora`,
`auditoria` (escritura) y `roster` (solo lectura, ADR 33)—, nunca sobre
`catalogos`. `op_solicitudes` (esquema `solicitudes`, ADR 39) solo hace `INSERT`
en `viajes.viaje`, `viajes.transicion_viaje`, `viajes.outbox` y
`auditoria.registro_auditoria`, para crear el viaje al aprobar la solicitud en
la misma transacción. Están escritas y comentadas en las migraciones. Ningún
otro rol de ningún otro servicio puede introducir otra sin un ADR.

## Piezas clave

- **Máquina de estados importada, no declarada:** se consume
  `pf-pkg-contracts/.../estados` (`EstadoViaje`, `PuedeTransicionar`, …).
  `viajes` es la única autoridad de transición; `viaje.estado` se restringe por
  constraint a los 10 tokens generados (migración `viajes/0007`; el viaje nace
  siempre en `APROBADO`, ADR 38). INCIDENCIA y SIN_SENAL son **condiciones
  ortogonales**, nunca estados (P15). La solicitud tiene su propia máquina
  (`estados.PuedeTransicionarSolicitud`) en `internal/solicitudes`.
- **Reserva por exclusión:** `asignacion.reserva_recurso` tiene
  `EXCLUDE USING gist (unidad_id WITH =, ventana WITH &&)` (extensión
  `btree_gist`). Se reserva la **unidad completa** (escolta de 1..N unidades);
  nunca custodios por separado ni `patrulla` como recurso aparte (ADR 31).
- **Auditoría como interceptor** (`internal/auditoria`): una función que envuelve
  la escritura y recibe la tx abierta, nunca un cliente omitible. El registro se
  escribe en la misma tx que el cambio (P3).
- **Outbox único por agregado (ADR 35):** todos los eventos `viaje.*` salen de
  un solo outbox en `viajes`; `asignacion` escribe `viaje.asignado`/`reasignado`
  ahí dentro de su transacción (vía la excepción de GRANT). `bitacora` y
  `auditoria` no publican eventos.
- **Outboxes por esquema:** además del de `viajes`, `solicitudes.outbox`
  (`solicitud.creada`, `solicitud.estado_cambiado`) y `roster.outbox`
  (`unidad.cambiada`, que también se republica al arrancar, DEC-163 #16). Cada uno
  tiene su relay con el pool de su rol; los de `roster` y `solicitudes` exigen
  `search_path` de su esquema en el rol.
- **Consumidores** (en `Workers()`, solo si `core` inyecta `Subscriber` o
  `Broadcaster`):
  - `catalogo.actualizado` (`operacion-catalogos`) y `sesion.revocada`: dedup en
    memoria, sin tabla `inbox_evento` (ADR 34); invalidan la caché de aptitud y
    alimentan la proyección de revocación (ADR 26).
  - `alcance.cambiado` (`operacion-alcance`): proyección durable en
    `viajes.alcance_sujeto` (ver abajo).
  - `emergencia.nota_agregada` (`operacion-emergencia`): proyecta la nota a la
    bitácora del viaje; idempotente por `evento_id` en la base.
  - `sin_senal.detectado` / `sin_senal.recuperado` (`operacion-sin-senal`): abren
    y cierran la condición `SIN_SENAL` en `viajes.condicion_viaje`, sin cambiar
    el estado; al cerrarse el viaje la condición se cierra en la misma
    transacción (DEC-166).
- **Alcance del monitoreo por cliente (DEC-149, tracer.41):** `jefe_operativo`
  y `administrador` ven todos los viajes; `monitorista`, `supervisor` y
  `coordinador`, los de sus clientes efectivos que pasaron por `APROBADO`;
  `ejecutivo`, `403`; `reaccion`, `403` salvo `obtenerViaje` y
  `obtenerAsignacion` de su caso. Fuera de alcance, el viaje no aparece en la
  lista y toda operación sobre él responde `404`. Una sola guarda
  (`exigirAlcance`, `facultades.go`) para HTTP y la fachada; la regla vive en
  `internal/alcance`. Los clientes efectivos salen de la proyección de
  `alcance.cambiado` en `viajes.alcance_sujeto` (en Postgres: el consumidor es
  durable y comparte grupo entre réplicas), reconstruida al arrancar con
  `identidad.listarAlcances` y su cursor; la réplica queda not-ready hasta
  converger. El cliente de la unidad (`roster.unidad.cliente_id`) es dato del
  roster y no interviene.
- **Tracto vigente del viaje (DEC-167 #6, DEC-187 #3):** `Viaje.tracto` sale de las
  cinco columnas `tracto_*` de `viajes.viaje` en `listarViajes` y `obtenerViaje`
  (es `null` si están vacías). `crearViaje` guarda el tracto que recibe. La ficha
  escribe en las mismas columnas, así que el tracto de la ficha sobrescribe al de
  la solicitud.
- **Aptitud informativa (DEC-055):** `AptitudRecursos` consulta aptitud pero
  **nunca gatea**. El único rechazo de asignación es la reserva fallida.
- **Solicitudes (E10, ADR 38 y 39):** `internal/solicitudes` crea, cotiza,
  reprograma, cancela, registra el pago y aprueba o rechaza; un worker de
  vencimiento corre sin bus. Al aprobar crea el viaje (mismo id) en la misma
  transacción, con el GRANT acotado de `op_solicitudes`.

## Aristas

- `operacion → catalogos` (puerto `AptitudRecursos`, en `ports.go`). Adaptador
  HTTP en `adapters/http/`; el en proceso vive en `pf-svc-core`, no aquí.
- `operacion → identidad` restringida a revocación (`listarRevocadas`,
  `obtenerSesion`; DEC-051, puerto `Revocacion`) y, desde tracer.41, al
  snapshot de alcances (`listarAlcances`; DEC-149 #20, puerto `Alcances`, que
  amplía DEC-051). Adaptador HTTP en `adapters/http/alcances.go`; en `core` se
  pasa la sub-fachada `Alcances()` de `identidad`.
- `operacion → catalogos` también lee clientes (`obtenerCliente`, puerto
  `AtomosCatalogo`) para validar el `cliente_id` de una unidad.
- No llama a `mensajeria`, `reportes`, `realtime` ni `procesamiento`: todo les
  llega por evento (y `procesamiento` le entrega `sin_senal.*` por el bus). No importa ningún otro `pf-svc-*`.

## Rutas HTTP

`Routes(mux)` monta las rutas protegidas bajo `/api/v1` solo si `Deps.Verificador`
no es nil; sin él no monta ninguna (nunca un endpoint sin autenticar). Toda ruta
de `/viajes/{id}/...` pasa antes por la guarda de alcance. `crearViaje`,
`listarViajes` y `obtenerViaje` no se montan: los sirve `bff` en proceso vía
`Consultas()`.

- **Viaje:** `POST .../transiciones`, `GET|POST|PATCH .../asignacion`,
  `PATCH .../eta`, `PATCH .../fecha-hora`, `GET|PATCH .../ficha`,
  `GET|POST .../bitacora`, `GET|POST .../incidencias`,
  `PATCH .../incidencias/{iid}`, `GET|POST .../estadias`,
  `PATCH .../estadias/{eid}`, `POST .../descargas`, `GET .../adjuntos`,
  `POST .../adjuntos/intenciones-subida`, `GET .../adjuntos/{aid}/descarga`.
- **Roster:** `GET|POST /unidades`, `GET|PATCH /unidades/{id}`.
- **Solicitudes:** `POST|GET /solicitudes`, `GET /solicitudes/{id}`,
  `GET .../historico`, `PUT .../cotizacion`, `PUT .../fecha-hora`,
  `POST .../rechazo-cotizacion`, `POST .../cancelacion`, `PUT .../pago`,
  `POST .../reversa-pago`, `POST .../aprobacion`, `POST .../rechazo`.

Las firmas y los cuerpos salen de `pf-pkg-contracts` (`operacion.yaml`).

## Migraciones

Embebidas en `migrations/` (`migrations.FS`), una carpeta por esquema
(`viajes`, `bitacora`, `auditoria`, `roster`, `asignacion`, `solicitudes`).
Orden y aplicación en dos fases (todos los `0001`, luego los `0002`) documentados
en `migrations/migrations.go`: `op_asignacion` se crea en el último esquema y los
GRANT cruzados viven en los `0002` de los demás. Las aplica `cmd/migrate` de
`pf-svc-core`, no este repo. Requisito de despliegue: los roles `op_roster` y
`op_solicitudes` necesitan `search_path` de su esquema (sus outboxes se usan sin
calificar).

## Pruebas y CI

```bash
go build ./... && go vet ./... && go test ./...
```

Las pruebas de integración se saltan sin Postgres. Para correrlas, define
`OPERACION_TEST_DB` con un DSN con privilegios de `CREATE ROLE` y `CREATE SCHEMA`
(`internal/dbtest`). El CI (`.github/workflows/ci.yml`, Go 1.27) corre build, vet,
test, el build de `cmd/api` y `arch-test` (`pf-pkg-platform-go/tools/arch-test`),
que verifica las dos únicas aristas salientes (`catalogos` e `identidad`). Los
repos `AI27-Tech/*` son privados: en local, `GOPRIVATE=github.com/AI27-Tech/*`.

## Correr standalone (I5)

`cmd/api` arranca solo para comprobar que el módulo vive sin `core` (`/health` y
`/ready`). **No monta las rutas de negocio**: no cablea `Verificador`, ni bus, ni
el pool de `solicitudes`, ni aplica migraciones (hay un `TODO` en `main.go`); su
adaptador de átomos es un stub. El servicio completo corre dentro de `pf-svc-core`.

```bash
SERVICE_NAME=operacion HTTP_ADDR=:8080 \
  DB_VIAJES_URL="postgres://op_viajes@localhost/ai27?sslmode=disable" \
  DB_ASIGNACION_URL="postgres://op_asignacion@localhost/ai27?sslmode=disable" \
  DB_BITACORA_URL="postgres://op_bitacora@localhost/ai27?sslmode=disable" \
  DB_AUDITORIA_URL="postgres://op_auditoria@localhost/ai27?sslmode=disable" \
  DB_ROSTER_URL="postgres://op_roster@localhost/ai27?sslmode=disable" \
  CATALOGOS_BASE_URL="http://localhost:8081" \
  go run ./cmd/api
```

`HTTP_ADDR` (por defecto `:8080`), `SERVICE_NAME` y `OTEL_EXPORTER_URL` (opcional)
vienen de la plantilla `pf-pkg-platform-go/config`.

## Ramas

`pf-op-m` / `pf-op-d` / `pf-op-q`. Se trabaja en `pf-op-d`.
