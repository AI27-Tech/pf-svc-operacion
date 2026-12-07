// Package consumidores reúne los consumidores durables V1 de operacion, que se
// exponen por Module.Workers() con su propia suscripción durable (DEC-057) y su
// DLQ/cuarentena (ADR 29):
//
//   - catalogo.actualizado → invalida la entrada correspondiente de la caché de
//     catalogos (del lado consumidor, detrás del puerto AptitudRecursos).
//   - sesion.revocada → alimenta la proyección local de tombstones; la réplica
//     queda not-ready hasta converger con snapshot + cursor (ADR 26). El
//     snapshot/fallback llama a identidad por la arista restringida (DEC-051,
//     puerto Revocacion con solo listarRevocadas y obtenerSesion). (Vive en
//     internal/autorizacion, no aquí; se lista por completitud del inventario.)
//   - emergencia.nota_agregada → proyecta cada nota de emergencia al histórico
//     del viaje (E7, tracer.17, DEC-100). Ver emergencia.go.
//
// IDEMPOTENCIA — dos regímenes según el efecto:
//
//   - EN MEMORIA (ADR 34, DEC-067): catalogo.actualizado y sesion.revocada
//     deduplican por evento_id en memoria; NO hay tabla inbox_evento. Su efecto
//     vive en memoria (invalidar una entrada de caché / actualizar la proyección
//     de revocación, que ADR 26 reconstruye desde snapshot), así que no hay
//     escritura a la base a la que encadenar un inbox. La robustez ante reinicio
//     la da el snapshot + cursor, no una tabla durable.
//
//   - DURABLE: emergencia.nota_agregada escribe en bitácora, así que su
//     idempotencia la da el INSERT idempotente por evento_id del servicio de
//     histórico (RegistrarDesdeEvento); el consumidor no deduplica por su cuenta.
//
//   - sin_senal.detectado / sin_senal.recuperado → abren y cierran la condición
//     SIN_SENAL del viaje (E2-T14, DEC-166, tracer.55). Ver sinsenal.go. Su
//     idempotencia es durable: la dan las reglas del contrato sobre
//     viajes.condicion_viaje (viajes.AbrirSinSenal / CerrarSinSenal).
//
// V2 (NO scaffoldeado): telemetria.alerta no está en el inventario del tracer
// (operacion.md (g), ADR 5).
//
// Los consumidores se prueban contra bus/memory; el adaptador del broker real
// espera a ADR 32.
package consumidores
