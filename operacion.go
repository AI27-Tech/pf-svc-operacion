// Package operacion es el dueño del progreso de un viaje —su creación, su
// máquina de estados, su asignación de recursos, su bitácora y su auditoría
// probatoria— dentro de UNA sola frontera transaccional indivisible
// (operacion.md (a)). Además es dueño del roster de `unidades` (ADR 31 §5).
//
// Cuatro módulos internos (viajes, asignacion, bitacora, auditoria) bajo cuatro
// esquemas y cuatro roles, que comparten la TRANSACCIÓN, no el acoplamiento
// (operacion.md (e)). No es un error que sean cuatro esquemas en un servicio:
// repartirlos entre servicios convierte la asignación en sagas que sobrevenden.
//
// Capa de dominio. Arista síncrona saliente: una sola, hacia catalogos (y la
// restringida a identidad para revocación y el snapshot de alcances, DEC-051 y
// DEC-149 #20). No llama a mensajeria,
// reportes, realtime ni procesamiento: todo les llega por evento.
//
// Vive en el deployable `core`; cmd/api solo existe para arranque standalone
// (I5). Scaffolding inicial: el cableado y la estructura existen; la lógica de
// negocio real todavía no.
//
// V2 (no scaffoldeado): sin_senal.detectado/.recuperado y telemetria.alerta no
// están en el inventario del tracer (operacion.md (g), ADR 5).
package operacion

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"time"

	operclient "github.com/AI27-Tech/pf-pkg-contracts/packages/api-client-go/operacion"
	"github.com/AI27-Tech/pf-pkg-platform-go/auth"
	"github.com/AI27-Tech/pf-pkg-platform-go/bus"
	platformerrors "github.com/AI27-Tech/pf-pkg-platform-go/errors"
	"github.com/AI27-Tech/pf-pkg-platform-go/outbox"
	"github.com/AI27-Tech/pf-pkg-platform-go/pgxpool"
	"github.com/AI27-Tech/pf-pkg-platform-go/worker"
	"github.com/AI27-Tech/pf-svc-operacion/internal/adjuntos"
	"github.com/AI27-Tech/pf-svc-operacion/internal/alcance"
	"github.com/AI27-Tech/pf-svc-operacion/internal/asignacion"
	"github.com/AI27-Tech/pf-svc-operacion/internal/auditoria"
	"github.com/AI27-Tech/pf-svc-operacion/internal/autorizacion"
	"github.com/AI27-Tech/pf-svc-operacion/internal/bitacora"
	"github.com/AI27-Tech/pf-svc-operacion/internal/catalogoscache"
	"github.com/AI27-Tech/pf-svc-operacion/internal/consumidores"
	"github.com/AI27-Tech/pf-svc-operacion/internal/descargas"
	"github.com/AI27-Tech/pf-svc-operacion/internal/roster"
	"github.com/AI27-Tech/pf-svc-operacion/internal/solicitudes"
	"github.com/AI27-Tech/pf-svc-operacion/internal/viajes"
	"github.com/google/uuid"
)

// Pools agrupa los cinco pools, uno por rol/esquema (operacion.md (e), ADR 33).
// Es el único servicio con esta forma. Nunca se comparte un pool entre roles,
// aunque los módulos compartan proceso y transacción (I1).
type Pools struct {
	Viajes     *pgxpool.Pool // rol op_viajes
	Asignacion *pgxpool.Pool // rol op_asignacion (excepción de GRANT cruzado, ADR 31/35)
	Bitacora   *pgxpool.Pool // rol op_bitacora
	Auditoria  *pgxpool.Pool // rol op_auditoria
	Roster     *pgxpool.Pool // rol op_roster (roster de unidades, ADR 33), con search_path=roster para su outbox (unidad.cambiada)
	// Solicitudes es el pool del rol op_solicitudes (módulo `solicitudes`, ADR 38 y
	// 39), con search_path=solicitudes para que el publicador resuelva su outbox.
	// Opcional: sin él no se monta ninguna ruta de solicitudes.
	Solicitudes *pgxpool.Pool
}

// Deps agrupa los puertos de salida ya resueltos por la raíz.
type Deps struct {
	// Aptitud es la arista a catalogos (lectura de átomos + aptitud informativa).
	Aptitud AptitudRecursos
	// Atomos es la lectura por id de vehículos y custodios de catalogos (misma
	// arista), con la que el roster deriva el tipo de la unidad y valida sus
	// referencias (E8-T21). Si es nil, crearUnidad y modificarUnidad con vehículo
	// o custodios responden 503: no se arma una unidad sin poder validarla.
	Atomos AtomosCatalogo
	// Revocacion es la arista restringida a identidad (DEC-051). Opcional en el
	// esqueleto; sin ella, la autorización corre sin proyección de tombstones.
	Revocacion Revocacion
	// Alcances es listarAlcances de identidad (DEC-149 #20): reconstruye al
	// arrancar la proyección de alcance.cambiado. Solo se usa con Subscriber. Sin
	// ella el consumidor arranca sin snapshot; sin Subscriber no hay proyección
	// viva y monitorista, supervisor y coordinador no ven ningún viaje (falla
	// cerrado).
	Alcances Alcances
	// Verificador autentica las rutas protegidas que operacion monta por sí misma
	// (como bff): la interfaz común Routes(mux) no lleva verificador, así que el
	// módulo se autentica solo. Si es nil, no se monta ninguna ruta protegida (no
	// se crea un endpoint sin autenticar). La raíz lo inyecta (el autenticador real
	// o el stub de desarrollo).
	Verificador auth.Authenticator
	// BusPublisher es el publicador del bus que usa el Relay de outbox para
	// drenar los eventos viaje.* del esquema `viajes` (ADR 35), los solicitud.* del
	// esquema `solicitudes` y los unidad.* de `roster` (outbox propio cada uno, ADR 35
	// solo unifica viaje.*).
	// Agnóstico al transporte (bus/memory en desarrollo; broker en
	// espera de ADR 32). Si es nil, Workers() no arranca el relay: el módulo
	// escribe eventos a la tabla pero no los publica (arranque standalone sin bus).
	BusPublisher bus.Publisher
	// Broadcaster es el puerto de difusión del bus (ADR 29 §3). Si no es nil,
	// operacion construye internamente su proyección de tombstones y arranca el
	// consumidor de sesion.revocada que la alimenta; el middleware de Routes
	// consulta esa MISMA proyección (rechaza una sesión revocada, ADR 26 §3). La
	// proyección es asunto interno de operacion (no la construye la raíz): así el
	// middleware y el worker comparten instancia por construcción. Nil en
	// desarrollo sin bus: las rutas se protegen solo con verificación de firma.
	Broadcaster bus.Broadcaster
	// Subscriber es el bus durable del que operacion consume catalogo.actualizado
	// (DEC-057, E5-T5) para invalidar su caché en proceso de aptitud. Si no es
	// nil, New envuelve el puerto Aptitud con la caché (internal/catalogoscache) y
	// arranca el consumidor durable que la invalida; así la lectura de aptitud y
	// la invalidación comparten la MISMA instancia de caché por construcción. Nil
	// en arranque standalone sin bus: entonces Aptitud se usa sin caché (lectura
	// directa a catalogos), que es correcto —sin bus no hay evento que invalide,
	// y una caché sin invalidación solo acumularía obsolescencia—.
	Subscriber bus.Subscriber
}

// Module es la instancia construida del módulo operacion.
type Module struct {
	pools      Pools
	deps       Deps
	viajes     *viajes.Servicio
	asignacion *asignacion.Servicio
	bitacora   *bitacora.Servicio
	adjuntos   *adjuntos.Servicio
	descargas  *descargas.Servicio
	roster     *roster.Servicio
	// solicitudes son los casos de uso de la solicitud (E10). nil sin
	// Pools.Solicitudes.
	solicitudes *solicitudes.Servicio
	// relayRoster drena roster.outbox (unidad.cambiada) y republicacionRoster
	// republica el estado inicial de las unidades al arrancar. nil sin pool de
	// roster o sin Deps.BusPublisher.
	relayRoster         worker.Worker
	republicacionRoster worker.Worker
	// relaySolicitudes drena solicitudes.outbox (solicitud.*). nil sin pool o sin
	// Deps.BusPublisher.
	relaySolicitudes worker.Worker
	// vencimiento cierra en VENCIDA las cotizaciones sin pago cuya vigencia
	// terminó (E10-T7). nil sin Pools.Solicitudes; no necesita bus.
	vencimiento worker.Worker
	// auditoriaConsulta lee la bitácora probatoria para la composición del
	// expediente de descarga (E6-T3). Solo lectura, con el rol op_auditoria.
	auditoriaConsulta *auditoria.ServicioConsulta
	// relay drena viajes.outbox al bus. nil si Deps.BusPublisher no se inyectó
	// (arranque standalone sin bus); en ese caso Workers() no lo arranca.
	relay worker.Worker
	// revocacion es la proyección local de tombstones (ADR 26 §3). La construye
	// New cuando hay Broadcaster; el middleware la consulta y el consumidor la
	// alimenta. Nil sin bus. Es un tipo de internal/: por eso operacion la crea y
	// la retiene aquí, no la raíz.
	revocacion *autorizacion.Proyeccion
	// consumidor es el worker de sesion.revocada (envuelto por el reconstructor de
	// snapshot). nil sin Broadcaster.
	consumidor worker.Worker
	// consumidorCatalogos es el worker durable de catalogo.actualizado que
	// invalida la caché de aptitud (E5-T5). nil sin Subscriber.
	consumidorCatalogos worker.Worker
	// alcance es la proyección de alcance.cambiado (sujeto → clientes efectivos,
	// DEC-149) en viajes.alcance_sujeto. La leen las guardas de alcance; la
	// escribe consumidorAlcance. Siempre existe: sin consumidor queda vacía.
	alcance *alcance.Proyeccion
	// consumidorAlcance es el worker durable de alcance.cambiado, envuelto por la
	// reconstrucción con listarAlcances si hay Deps.Alcances. nil sin Subscriber.
	consumidorAlcance worker.Worker
	// consumidorEmergencia es el worker durable de emergencia.nota_agregada que
	// proyecta cada nota de emergencia al histórico/bitácora del viaje (E7,
	// tracer.17, DEC-100). nil sin Subscriber.
	consumidorEmergencia worker.Worker
	// consumidorSinSenal es el worker durable de sin_senal.detectado y
	// sin_senal.recuperado que abre y cierra la condición SIN_SENAL (E2-T14,
	// DEC-166). nil sin Subscriber.
	consumidorSinSenal worker.Worker
}

// umbralFrescura es la ventana tras la cual el canal de revocación se considera
// obsoleto y las rutas protegidas caen al fallback durable con identidad
// (ADR 26 §5). Normativo, no configurable por despliegue.
const umbralFrescura = 15 * time.Second

// New recibe los pools por rol y los puertos ya resueltos. No lee entorno
// (00 regla 4): la raíz cablea todo. Construye el publicador de outbox y el
// caso de uso de viajes sobre el pool del rol op_viajes.
func New(p Pools, d Deps) (*Module, error) {
	pub := outbox.NewPublisher()
	asig := asignacion.NewServicio(p.Asignacion, pub)
	m := &Module{
		pools:      p,
		deps:       d,
		viajes:     viajes.NewServicio(p.Viajes, pub).ConLiberador(asig),
		asignacion: asig,
		bitacora:   bitacora.NewServicio(p.Bitacora),
		// Roster de unidades con su rol dueño op_roster; la guarda de reserva
		// vigente la presta asignacion con op_asignacion (DEC-142 #5, I1).
		roster: roster.NewServicio(p.Roster, d.Atomos, asig, pub),
		// Evidencia del viaje (E6-T4): metadata con op_bitacora, rastro con
		// op_auditoria (dos pools, un rol cada uno, I1). El almacén de objetos es
		// un stub hasta ADR 32 (MinIO): firma URL de marcador, los bytes no pasan
		// por el servicio. shortcut: URL de marcador, se reemplaza con el adaptador
		// real cuando ADR 32 aterrice.
		adjuntos: adjuntos.NewServicio(p.Bitacora, p.Auditoria, adjuntos.AlmacenStub{}),
		// registrarDescargaViaje (AI27-80): lee el viaje con op_viajes y escribe el
		// rastro de auditoría con el rol dueño op_auditoria vía el interceptor. Dos
		// pools, uno por rol (I1); sin GRANT cruzado a op_viajes (ADR 31/33).
		descargas: descargas.NewServicio(p.Viajes, p.Auditoria),
		// Consulta de la auditoría probatoria para componer la descarga (E6-T3).
		// Lee con op_auditoria (SELECT sobre registro_auditoria); no escribe.
		auditoriaConsulta: auditoria.NewServicioConsulta(p.Auditoria),
		// Proyección de alcance en el esquema viajes, con op_viajes (DEC-149).
		alcance: alcance.NuevaProyeccion(p.Viajes),
	}
	// El outbox de la familia viaje.* es el del esquema `viajes` (ADR 35, DEC-068):
	// lleva todos los eventos viaje.* (incluidos los que asignacion escribe ahí
	// por la excepción de GRANT). Un relay sobre el pool op_viajes lo drena; el
	// módulo solicitudes tiene su propio outbox y su propio relay (más abajo).
	// Corre con search_path=viajes, igual que el Publisher que ya lo escribe.
	if d.BusPublisher != nil {
		m.relay = outbox.NewRelay("outbox-relay:viajes", p.Viajes, d.BusPublisher, outbox.RelayOpciones{})
	}
	// Roster: su propio outbox (roster.outbox, unidad.cambiada, E2-T12) y su propio
	// relay con el pool de op_roster, que debe traer search_path=roster. Al arrancar
	// republica el estado vigente de cada unidad (estado inicial de procesamiento);
	// sin bus no hay quien drene, así que ni relay ni republicación.
	if d.BusPublisher != nil && p.Roster != nil {
		m.relayRoster = outbox.NewRelay("outbox-relay:roster", p.Roster, d.BusPublisher, outbox.RelayOpciones{})
		m.republicacionRoster = roster.NuevoWorkerRepublicacion(m.roster, 0)
	}
	// Módulo solicitudes: su propio outbox y su propio relay, con su pool (rol
	// op_solicitudes); ningún worker cruza esquemas (operacion.md (g)).
	if p.Solicitudes != nil {
		m.solicitudes = solicitudes.NewServicio(p.Solicitudes, pub)
		m.vencimiento = solicitudes.NuevoWorkerVencimiento(m.solicitudes, 0)
		if d.BusPublisher != nil {
			m.relaySolicitudes = outbox.NewRelay("outbox-relay:solicitudes", p.Solicitudes, d.BusPublisher, outbox.RelayOpciones{})
		}
	}
	// Proyección de tombstones y su consumidor (ADR 26 §3): solo con Broadcaster.
	// operacion es dueño de su proyección para que el middleware (Routes) y el
	// consumidor (Workers) compartan la MISMA instancia por construcción.
	if d.Broadcaster != nil {
		proy := autorizacion.NuevaProyeccion()
		m.revocacion = proy
		senal := autorizacion.NuevaSenalCanal(time.Now)
		// La regla de frescura/fallback (ADR 26 §5) necesita la arista a identidad
		// (puerto Revocacion). Sin ella, la proyección queda en solo-tombstones
		// locales: marca lo que llega por el canal, pero no puede caer al fallback
		// durable. Degradación segura y documentada, no fallo de arranque.
		if d.Revocacion != nil {
			proy.ConFrescura(time.Now, senal, autorizacion.NuevaAutoridad(d.Revocacion), umbralFrescura)
		}
		cons, err := autorizacion.NuevoConsumidorRevocacion(d.Broadcaster, proy, senal)
		if err != nil {
			return nil, err
		}
		// Reconstrucción por snapshot (ADR 26 §4): precarga las revocadas vigentes
		// de identidad y queda not-ready hasta converger. Sin Revocacion no hay de
		// dónde precargar; se arranca el consumidor desnudo (sin snapshot inicial).
		if d.Revocacion != nil {
			m.consumidor = autorizacion.NuevoReconstructor(cons, d.Revocacion, proy)
		} else {
			m.consumidor = cons
		}
	}
	// Caché de aptitud + su consumidor de invalidación (E5-T5): solo con Subscriber
	// y con un puerto Aptitud que envolver. Se envuelve el Aptitud inyectado con la
	// caché en proceso y se guarda de vuelta en deps, de modo que todo caso de uso
	// que lea aptitud por m.deps.Aptitud use la MISMA instancia que el consumidor
	// invalida (igual que la proyección de tombstones: construida aquí, compartida
	// por construcción). Sin Subscriber no se cachea (ver Deps.Subscriber).
	if d.Subscriber != nil && d.Aptitud != nil {
		cache := catalogoscache.Nueva(d.Aptitud, 0) // 0 ⇒ TTL por defecto
		m.deps.Aptitud = cache
		cons := consumidores.NuevoConsumidorCatalogo(cache)
		handler := func(ctx context.Context, s bus.Sobre) error {
			return cons.Procesar(ctx, s)
		}
		w, err := d.Subscriber.Subscribe(
			"operacion-catalogos",
			bus.SensibilidadAmplia,
			[]string{consumidores.TipoCatalogoActualizado},
			handler,
		)
		if err != nil {
			return nil, err
		}
		m.consumidorCatalogos = w
	}
	// Consumidor durable de alcance.cambiado (DEC-149 #20): mantiene la
	// proyección en Postgres, compartida por las réplicas. Con Alcances, la
	// reconstrucción por snapshot + cursor lo envuelve y deja la réplica
	// not-ready hasta converger (patrón ADR 26 §4).
	if d.Subscriber != nil {
		cons := alcance.NuevoConsumidor(m.alcance)
		w, err := d.Subscriber.Subscribe(
			"operacion-alcance",
			bus.SensibilidadAmplia,
			[]string{alcance.TipoAlcanceCambiado},
			cons.Procesar,
		)
		if err != nil {
			return nil, err
		}
		if d.Alcances != nil {
			w = alcance.NuevoReconstructor(w, d.Alcances, m.alcance)
		}
		m.consumidorAlcance = w
	}
	// Consumidor durable de emergencia.nota_agregada (E7, tracer.17, DEC-100):
	// proyecta cada nota de emergencia al histórico/bitácora del viaje. Primer
	// consumidor durable RESTRINGIDO de operacion (el evento viaja por el tema
	// restringido). La idempotencia es durable (RegistrarDesdeEvento por
	// evento_id), no en memoria. Solo con Subscriber.
	if d.Subscriber != nil {
		cons := consumidores.NuevoConsumidorEmergenciaNota(m.bitacora)
		handler := func(ctx context.Context, s bus.Sobre) error {
			return cons.Procesar(ctx, s)
		}
		w, err := d.Subscriber.Subscribe(
			"operacion-emergencia",
			bus.SensibilidadRestringida,
			[]string{consumidores.TipoEmergenciaNotaAgregada},
			handler,
		)
		if err != nil {
			return nil, err
		}
		m.consumidorEmergencia = w
	}
	// Consumidor durable de sin_senal.* (E2-T14, DEC-166): abre y cierra la
	// condición SIN_SENAL del viaje en viajes.condicion_viaje, con op_viajes. Sensibilidad
	// amplia (identificadores e instantes). Idempotente por las reglas del servicio.
	if d.Subscriber != nil {
		cons := consumidores.NuevoConsumidorSinSenal(m.viajes, nil)
		w, err := d.Subscriber.Subscribe(
			"operacion-sin-senal",
			bus.SensibilidadAmplia,
			[]string{consumidores.TipoSinSenalDetectado, consumidores.TipoSinSenalRecuperado},
			cons.Procesar,
		)
		if err != nil {
			return nil, err
		}
		m.consumidorSinSenal = w
	}
	return m, nil
}

// Routes monta las rutas HTTP del módulo bajo /api/v1/... en el mux dado.
//
// Monta SOLO las rutas internas que bff no proxea (hoy: transicionar un viaje).
// crear/listar/obtener NO se montan aquí: los sirve bff vía Consultas() en core,
// y montarlos también provocaría una colisión de patrón en el mux.
//
// operacion se autentica a sí misma (como bff): la interfaz común Routes(mux) no
// lleva verificador, así que se envuelve cada ruta protegida con el verificador
// de Deps. Sin verificador no se monta nada (nunca un endpoint sin autenticar).
// La consulta de revocación va nil por ahora (la proyección de tombstones de
// operacion es DEC-057/058, aparte): se verifica la firma del token, no el
// tombstone.
func (m *Module) Routes(mux *http.ServeMux) {
	if m.deps.Verificador == nil {
		return
	}
	// La proyección de tombstones se consulta en cada ruta protegida (ADR 26 §3):
	// una sesión revocada se rechaza aunque su token siga siendo válido por firma.
	// Si no hay proyección (sin bus), se pasa un RevocationChecker nil de interfaz
	// (no un puntero nil envuelto) para que el middleware omita la consulta en vez
	// de hacer panic: en desarrollo las rutas valen solo por firma.
	var rev auth.RevocationChecker
	if m.revocacion != nil {
		rev = m.revocacion
	}
	protegido := auth.Middleware(m.deps.Verificador, rev)
	// Toda ruta /api/v1/viajes/{id}/... pasa por la guarda de alcance (DEC-149)
	// antes de cualquier efecto: fuera de alcance 404, rol sin la acción 403.
	mux.Handle("POST /api/v1/viajes/{id}/transiciones", protegido(m.enAlcance(alcance.Subrecurso, m.handleTransicionar)))
	mux.Handle("GET /api/v1/viajes/{id}/asignacion", protegido(m.enAlcance(alcance.Caso, m.handleObtenerAsignacion)))
	mux.Handle("POST /api/v1/viajes/{id}/asignacion", protegido(m.enAlcance(alcance.Subrecurso, m.handleAsignar)))
	mux.Handle("PATCH /api/v1/viajes/{id}/asignacion", protegido(m.enAlcance(alcance.Subrecurso, m.handleReasignar)))
	mux.Handle("PATCH /api/v1/viajes/{id}/eta", protegido(m.enAlcance(alcance.Subrecurso, m.handleFijarEta)))
	mux.Handle("POST /api/v1/viajes/{id}/bitacora", protegido(m.enAlcance(alcance.Subrecurso, m.handleRegistrarBitacora)))
	mux.Handle("GET /api/v1/viajes/{id}/bitacora", protegido(m.enAlcance(alcance.Subrecurso, m.handleListarBitacora)))
	// Condiciones ortogonales (E1-T6): incidencias y estadías. Abrir/cerrar
	// NINGUNA cambia viaje.estado (§C.2). Los sirve el módulo viajes (dueño de
	// condicion_viaje y de la nueva tabla estadia, mismo rol op_viajes).
	mux.Handle("POST /api/v1/viajes/{id}/incidencias", protegido(m.enAlcance(alcance.Subrecurso, m.handleAbrirIncidencia)))
	mux.Handle("PATCH /api/v1/viajes/{id}/incidencias/{iid}", protegido(m.enAlcance(alcance.Subrecurso, m.handleResolverIncidencia)))
	mux.Handle("POST /api/v1/viajes/{id}/estadias", protegido(m.enAlcance(alcance.Subrecurso, m.handleAbrirEstadia)))
	mux.Handle("PATCH /api/v1/viajes/{id}/estadias/{eid}", protegido(m.enAlcance(alcance.Subrecurso, m.handleCerrarEstadia)))
	mux.Handle("GET /api/v1/viajes/{id}/estadias", protegido(m.enAlcance(alcance.Subrecurso, m.handleListarEstadias)))
	// Descarga del expediente (AI27-80, E1-T7): bff compone la descarga e invoca a
	// operacion para DEJAR el rastro de auditoría (el rastro lo escribe operacion
	// en su transacción, no el bff). Sin cuerpo; responde el Viaje descargado.
	mux.Handle("POST /api/v1/viajes/{id}/descargas", protegido(m.enAlcance(alcance.Subrecurso, m.handleRegistrarDescarga)))
	// Evidencia del viaje (E6-T4 / E6-HU-027): listar metadatos, crear la
	// intención de subida (URL de vida corta) y autorizar la descarga. Los bytes
	// no pasan por operacion; cada acceso queda auditado (E1-T7).
	mux.Handle("GET /api/v1/viajes/{id}/adjuntos", protegido(m.enAlcance(alcance.Subrecurso, m.handleListarAdjuntos)))
	mux.Handle("POST /api/v1/viajes/{id}/adjuntos/intenciones-subida", protegido(m.enAlcance(alcance.Subrecurso, m.handleCrearIntencionSubidaAdjunto)))
	mux.Handle("GET /api/v1/viajes/{id}/adjuntos/{aid}/descarga", protegido(m.enAlcance(alcance.Subrecurso, m.handleDescargarAdjunto)))
	// Flujo interno del panel (E8-T9/T10/T12/T13): roster para asignar la escolta.
	mux.Handle("GET /api/v1/unidades", protegido(http.HandlerFunc(m.handleListarUnidades)))
	// Armado del roster (E8-T21, DEC-142).
	mux.Handle("POST /api/v1/unidades", protegido(http.HandlerFunc(m.handleCrearUnidad)))
	mux.Handle("GET /api/v1/unidades/{id}", protegido(http.HandlerFunc(m.handleObtenerUnidad)))
	mux.Handle("PATCH /api/v1/unidades/{id}", protegido(http.HandlerFunc(m.handleModificarUnidad)))
	mux.Handle("PATCH /api/v1/viajes/{id}/fecha-hora", protegido(m.enAlcance(alcance.Subrecurso, m.handleCompletarFechaHora)))
	mux.Handle("GET /api/v1/viajes/{id}/incidencias", protegido(m.enAlcance(alcance.Subrecurso, m.handleListarIncidencias)))
	mux.Handle("GET /api/v1/viajes/{id}/ficha", protegido(m.enAlcance(alcance.Subrecurso, m.handleObtenerFicha)))
	mux.Handle("PATCH /api/v1/viajes/{id}/ficha", protegido(m.enAlcance(alcance.Subrecurso, m.handleGuardarFicha)))
	m.rutasSolicitudes(mux, protegido)
}

// handleObtenerFicha atiende GET /api/v1/viajes/{id}/ficha.
func (m *Module) handleObtenerFicha(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		escribirError(w, platformerrors.NewValidacion("operacion: id de viaje inválido"))
		return
	}
	f, err := m.ficha(r.Context(), id)
	if err != nil {
		escribirError(w, err)
		return
	}
	escribirJSON(w, http.StatusOK, f)
}

// handleGuardarFicha atiende PATCH /api/v1/viajes/{id}/ficha. Un campo
// desconocido es 400 (additionalProperties: false). Como el tipo generado no
// distingue `"tracto": null` de una propiedad ausente, el handler lo detecta en
// el JSON crudo y lo pasa como &Tracto{} (borrar), según la regla de GuardarFicha.
func (m *Module) handleGuardarFicha(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		escribirError(w, platformerrors.NewValidacion("operacion: id de viaje inválido"))
		return
	}
	var body operclient.FichaTecnicaEntrada
	raw, err := leerEstricto(r, &body)
	if err != nil {
		escribirError(w, err)
		return
	}
	if body.Tracto == nil && campoNulo(raw, "tracto") {
		body.Tracto = &operclient.Tracto{}
	}
	f, err := m.guardarFicha(r.Context(), id, body)
	if err != nil {
		escribirError(w, err)
		return
	}
	escribirJSON(w, http.StatusOK, f)
}

// ficha aplica la guarda de lectura interna y lee la ficha (I3).
func (m *Module) ficha(ctx context.Context, id operclient.Id) (*operclient.FichaTecnica, error) {
	if err := exigirInterno(ctx, "obtenerFicha"); err != nil {
		return nil, err
	}
	return m.viajes.ObtenerFicha(ctx, id)
}

// guardarFicha aplica la facultad de guardarFicha y guarda (I3).
func (m *Module) guardarFicha(ctx context.Context, id operclient.Id, body operclient.FichaTecnicaEntrada) (*operclient.FichaTecnica, error) {
	if err := exigirFacultad(ctx, "guardarFicha"); err != nil {
		return nil, err
	}
	return m.viajes.GuardarFicha(ctx, id, body)
}

// handleListarIncidencias atiende GET /api/v1/viajes/{id}/incidencias.
func (m *Module) handleListarIncidencias(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		escribirError(w, platformerrors.NewValidacion("operacion: id de viaje inválido"))
		return
	}
	var params operclient.ListarIncidenciasParams
	if c := r.URL.Query().Get("cursor"); c != "" {
		cur := operclient.Cursor(c)
		params.Cursor = &cur
	}
	pag, err := m.incidencias(r.Context(), id, params)
	if err != nil {
		escribirError(w, err)
		return
	}
	escribirJSON(w, http.StatusOK, pag)
}

// incidencias aplica la guarda de audiencia y lee el histórico (I3).
func (m *Module) incidencias(ctx context.Context, id operclient.Id, params operclient.ListarIncidenciasParams) (*operclient.PaginaIncidencias, error) {
	if err := exigirInterno(ctx, "listarIncidencias"); err != nil {
		return nil, err
	}
	return m.viajes.ListarIncidencias(ctx, id, params)
}

// handleCompletarFechaHora atiende PATCH /api/v1/viajes/{id}/fecha-hora.
func (m *Module) handleCompletarFechaHora(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		escribirError(w, platformerrors.NewValidacion("operacion: id de viaje inválido"))
		return
	}
	var body operclient.FechaHoraEntrada
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		escribirError(w, platformerrors.NewValidacion("operacion: cuerpo de la petición inválido: %v", err))
		return
	}
	v, err := m.fechaHora(r.Context(), id, body)
	if err != nil {
		escribirError(w, err)
		return
	}
	escribirJSON(w, http.StatusOK, v)
}

// fechaHora aplica la facultad de completarFechaHora y delega en viajes (I3).
func (m *Module) fechaHora(ctx context.Context, id operclient.Id, body operclient.FechaHoraEntrada) (*operclient.Viaje, error) {
	if err := exigirFacultad(ctx, "completarFechaHora"); err != nil {
		return nil, err
	}
	if body.FechaHoraServicio.IsZero() {
		return nil, platformerrors.NewValidacion("operacion: fecha_hora_servicio es obligatoria")
	}
	return m.viajes.CompletarFechaHora(ctx, id, body)
}

// handleListarUnidades atiende GET /api/v1/unidades: una página del roster.
func (m *Module) handleListarUnidades(w http.ResponseWriter, r *http.Request) {
	var params operclient.ListarUnidadesParams
	if c := r.URL.Query().Get("cursor"); c != "" {
		cur := operclient.Cursor(c)
		params.Cursor = &cur
	}
	pag, err := m.unidades(r.Context(), params)
	if err != nil {
		escribirError(w, err)
		return
	}
	escribirJSON(w, http.StatusOK, pag)
}

// unidades aplica la facultad de listarUnidades y lee el roster (I3).
func (m *Module) unidades(ctx context.Context, params operclient.ListarUnidadesParams) (*operclient.PaginaUnidades, error) {
	if err := exigirFacultad(ctx, "listarUnidades"); err != nil {
		return nil, err
	}
	return m.roster.Listar(ctx, params)
}

// handleCrearUnidad atiende POST /api/v1/unidades. Un campo fuera del contrato
// (p. ej. `tipo`, que se deriva del vehículo) es 400: additionalProperties false.
func (m *Module) handleCrearUnidad(w http.ResponseWriter, r *http.Request) {
	var body operclient.UnidadEntrada
	if err := decodificarEstricto(r, &body); err != nil {
		escribirError(w, err)
		return
	}
	u, err := m.crearUnidad(r.Context(), body)
	if err != nil {
		escribirError(w, err)
		return
	}
	escribirJSON(w, http.StatusCreated, u)
}

// handleObtenerUnidad atiende GET /api/v1/unidades/{id}.
func (m *Module) handleObtenerUnidad(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		escribirError(w, platformerrors.NewValidacion("operacion: id de unidad inválido"))
		return
	}
	u, err := m.obtenerUnidad(r.Context(), id)
	if err != nil {
		escribirError(w, err)
		return
	}
	escribirJSON(w, http.StatusOK, u)
}

// handleModificarUnidad atiende PATCH /api/v1/unidades/{id}; mismo decodificado
// estricto que el alta. Como en la ficha, el tipo generado no distingue
// `"cliente_id": null` (quitar el cliente) de la propiedad ausente (no tocarlo):
// el handler lo lee en el JSON crudo y lo pasa como &roster.QuitarCliente.
func (m *Module) handleModificarUnidad(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		escribirError(w, platformerrors.NewValidacion("operacion: id de unidad inválido"))
		return
	}
	body, err := leerUnidadModificacion(r)
	if err != nil {
		escribirError(w, err)
		return
	}
	u, err := m.modificarUnidad(r.Context(), id, body)
	if err != nil {
		escribirError(w, err)
		return
	}
	escribirJSON(w, http.StatusOK, u)
}

// leerUnidadModificacion decodifica el PATCH de una unidad: `"cliente_id": null`
// llega como &roster.QuitarCliente; ausente, como nil (DEC-149 #2).
func leerUnidadModificacion(r *http.Request) (operclient.UnidadModificacion, error) {
	var body operclient.UnidadModificacion
	raw, err := leerEstricto(r, &body)
	if err == nil && body.ClienteId == nil && campoNulo(raw, "cliente_id") {
		body.ClienteId = &roster.QuitarCliente
	}
	return body, err
}

// decodificarEstricto lee el cuerpo JSON rechazando propiedades desconocidas (400).
func decodificarEstricto(r *http.Request, v any) error {
	_, err := leerEstricto(r, v)
	return err
}

// leerEstricto es decodificarEstricto que además devuelve el cuerpo crudo, para
// los PATCH que distinguen `null` de una propiedad ausente (campoNulo).
func leerEstricto(r *http.Request, v any) ([]byte, error) {
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, platformerrors.NewValidacion("operacion: cuerpo de la petición inválido: %v", err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return nil, platformerrors.NewValidacion("operacion: cuerpo de la petición inválido: %v", err)
	}
	return raw, nil
}

// campoNulo dice si el objeto JSON raw trae la propiedad campo con valor null.
// Ausente no es null: es "no tocar" en un PATCH.
func campoNulo(raw []byte, campo string) bool {
	var props map[string]json.RawMessage
	return json.Unmarshal(raw, &props) == nil && string(bytes.TrimSpace(props[campo])) == "null"
}

// crearUnidad, obtenerUnidad y modificarUnidad aplican la facultad (DEC-142 #3)
// y delegan en el roster; las comparten HTTP y la fachada (I3).
func (m *Module) crearUnidad(ctx context.Context, body operclient.UnidadEntrada) (*operclient.Unidad, error) {
	if err := exigirFacultadInterna(ctx, "crearUnidad"); err != nil {
		return nil, err
	}
	return m.roster.Crear(ctx, body)
}

func (m *Module) obtenerUnidad(ctx context.Context, id operclient.Id) (*operclient.Unidad, error) {
	if err := exigirFacultadInterna(ctx, "obtenerUnidad"); err != nil {
		return nil, err
	}
	return m.roster.Obtener(ctx, id)
}

func (m *Module) modificarUnidad(ctx context.Context, id operclient.Id, body operclient.UnidadModificacion) (*operclient.Unidad, error) {
	if err := exigirFacultadInterna(ctx, "modificarUnidad"); err != nil {
		return nil, err
	}
	return m.roster.Modificar(ctx, id, body)
}

// handleTransicionar atiende POST /api/v1/viajes/{id}/transiciones: lee el estado
// destino y la causa del cuerpo (TransicionEntrada) y delega en el caso de uso de
// viajes, que es la única autoridad de transición.
func (m *Module) handleTransicionar(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		escribirError(w, platformerrors.NewValidacion("operacion: id de viaje inválido"))
		return
	}
	var body operclient.TransicionEntrada
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		escribirError(w, platformerrors.NewValidacion("operacion: cuerpo de la petición inválido: %v", err))
		return
	}
	// El rol, la audiencia y el tenant del actor viajan en los claims (DEC-053/054).
	// El rol lo exige la guarda del cierre (DEC-020 #6 / DEC-060 #1). La audiencia y
	// el tenant habilitan la transición de cliente de E9-T7 (DEC-111): un cliente
	// solo cancela/rechaza su propio viaje (tenant = cliente, DEC-112).
	var rol, audiencia, tenantID, actor string
	if claims := auth.ClaimsFromContext(r.Context()); claims != nil {
		actor = claims.Subject
		rol = claims.Rol
		audiencia = string(claims.Audiencia)
		tenantID = claims.TenantID
	}
	v, err := m.viajes.Transicionar(r.Context(), id, body, rol, audiencia, tenantID, actor)
	if err != nil {
		escribirError(w, err)
		return
	}
	escribirJSON(w, http.StatusOK, v)
}

// handleObtenerAsignacion atiende GET /api/v1/viajes/{id}/asignacion: la escolta
// vigente del viaje. Solo audiencia Interno; el Cliente recibe 404 (DEC-132).
func (m *Module) handleObtenerAsignacion(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		escribirError(w, platformerrors.NewValidacion("operacion: id de viaje inválido"))
		return
	}
	e, err := m.escolta(r.Context(), id)
	if err != nil {
		escribirError(w, err)
		return
	}
	escribirJSON(w, http.StatusOK, e)
}

// escolta aplica la guarda de audiencia y lee la escolta. Es la única copia de la
// regla para HTTP y en proceso (I3).
func (m *Module) escolta(ctx context.Context, id operclient.Id) (*operclient.EscoltaVigente, error) {
	claims := auth.ClaimsFromContext(ctx)
	if claims == nil {
		return nil, platformerrors.NewNoAutorizado("operacion: obtenerAsignacion sin claims")
	}
	if claims.Audiencia == auth.AudienciaCliente {
		return nil, platformerrors.NewNoEncontrado("operacion: viaje no encontrado")
	}
	return m.asignacion.Escolta(ctx, id)
}

// handleAsignar atiende POST /api/v1/viajes/{id}/asignacion: lee las unidades de
// la escolta (AsignacionEntrada) y delega en el caso de uso de asignación, que
// reserva + transiciona + audita en una transacción indivisible.
func (m *Module) handleAsignar(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		escribirError(w, platformerrors.NewValidacion("operacion: id de viaje inválido"))
		return
	}
	var body operclient.AsignacionEntrada
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		escribirError(w, platformerrors.NewValidacion("operacion: cuerpo de la petición inválido: %v", err))
		return
	}
	a, err := m.asignar(r.Context(), id, body)
	if err != nil {
		escribirError(w, err)
		return
	}
	escribirJSON(w, http.StatusOK, a)
}

// asignar aplica la facultad de asignarRecursos (DEC-060 #1) y delega en
// asignacion. Es la única copia de la regla para HTTP y en proceso (I3). El
// alcance del viaje ya lo corrió quien llama (enAlcance / exigirAlcance), así que
// un viaje ajeno al monitorista da 404 antes que el 403 de rol, igual que
// completarFechaHora. Sin claims es 401: el actor queda en la auditoría.
func (m *Module) asignar(ctx context.Context, id operclient.Id, body operclient.AsignacionEntrada) (*operclient.Asignacion, error) {
	if err := exigirFacultad(ctx, "asignarRecursos"); err != nil {
		return nil, err
	}
	return m.asignacion.Asignar(ctx, id, body, auth.ClaimsFromContext(ctx).Subject)
}

// handleReasignar atiende PATCH /api/v1/viajes/{id}/asignacion: lee la escolta
// completa y el motivo (ReasignacionEntrada) y delega en el caso de uso, que
// libera la asignación vigente + reserva la nueva + audita en una tx indivisible.
func (m *Module) handleReasignar(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		escribirError(w, platformerrors.NewValidacion("operacion: id de viaje inválido"))
		return
	}
	var body operclient.ReasignacionEntrada
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		escribirError(w, platformerrors.NewValidacion("operacion: cuerpo de la petición inválido: %v", err))
		return
	}
	// DEC-157 #1: reasignar tiene la misma facultad que asignar (el alcance ya
	// lo corrió enAlcance, así que un viaje ajeno da 404 antes que el 403).
	if err := exigirFacultad(r.Context(), "asignarRecursos"); err != nil {
		escribirError(w, err)
		return
	}
	a, err := m.asignacion.Reasignar(r.Context(), id, body, auth.ClaimsFromContext(r.Context()).Subject)
	if err != nil {
		escribirError(w, err)
		return
	}
	escribirJSON(w, http.StatusOK, a)
}

// handleFijarEta atiende PATCH /api/v1/viajes/{id}/eta: lee el ETA capturado a
// mano (EtaEntrada) y delega en viajes. No es un cambio de estado (ADR 20).
func (m *Module) handleFijarEta(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		escribirError(w, platformerrors.NewValidacion("operacion: id de viaje inválido"))
		return
	}
	var body operclient.EtaEntrada
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		escribirError(w, platformerrors.NewValidacion("operacion: cuerpo de la petición inválido: %v", err))
		return
	}
	v, err := m.fijarEta(r.Context(), id, body)
	if err != nil {
		escribirError(w, err)
		return
	}
	escribirJSON(w, http.StatusOK, v)
}

func (m *Module) fijarEta(ctx context.Context, id operclient.Id, body operclient.EtaEntrada) (*operclient.Viaje, error) {
	if err := exigirFacultad(ctx, "fijarEta"); err != nil {
		return nil, err
	}
	return m.viajes.FijarEta(ctx, id, body)
}

// handleRegistrarBitacora atiende POST /api/v1/viajes/{id}/bitacora: lee el texto
// de la entrada (EntradaBitacoraEntrada) y delega en el caso de uso de bitácora,
// que inserta la entrada (append-only) y audita en la misma tx. 201 Created.
//
// NO existe handler de edición ni de borrado de entradas: la bitácora es
// append-only (E1-T5), y una corrección es una entrada nueva.
func (m *Module) handleRegistrarBitacora(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		escribirError(w, platformerrors.NewValidacion("operacion: id de viaje inválido"))
		return
	}
	var body operclient.EntradaBitacoraEntrada
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		escribirError(w, platformerrors.NewValidacion("operacion: cuerpo de la petición inválido: %v", err))
		return
	}
	e, err := m.registrarEntradaBitacora(r.Context(), id, body)
	if err != nil {
		escribirError(w, err)
		return
	}
	escribirJSON(w, http.StatusCreated, e)
}

func (m *Module) registrarEntradaBitacora(ctx context.Context, id operclient.Id, body operclient.EntradaBitacoraEntrada) (*operclient.EntradaBitacora, error) {
	if err := exigirFacultad(ctx, "registrarEntradaBitacora"); err != nil {
		return nil, err
	}
	return m.bitacora.RegistrarEntrada(ctx, id, body, auth.ClaimsFromContext(ctx).Subject)
}

// handleListarBitacora atiende GET /api/v1/viajes/{id}/bitacora: lee el cursor
// opcional de la query y delega en el caso de uso, que devuelve las entradas en
// orden cronológico (las más antiguas primero).
func (m *Module) handleListarBitacora(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		escribirError(w, platformerrors.NewValidacion("operacion: id de viaje inválido"))
		return
	}
	var params operclient.ListarBitacoraParams
	if c := r.URL.Query().Get("cursor"); c != "" {
		cur := operclient.Cursor(c)
		params.Cursor = &cur
	}
	pag, err := m.bitacora.ListarBitacora(r.Context(), id, params)
	if err != nil {
		escribirError(w, err)
		return
	}
	escribirJSON(w, http.StatusOK, pag)
}

// handleAbrirIncidencia atiende POST /api/v1/viajes/{id}/incidencias: lee el tipo
// interno y la descripción (IncidenciaEntrada) y delega en viajes, que abre la
// condición ortogonal INCIDENCIA sin tocar viaje.estado. El rol del actor viaja
// en los claims (operador/supervisor/administrador; reacción NO, DEC-028). 201.
func (m *Module) handleAbrirIncidencia(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		escribirError(w, platformerrors.NewValidacion("operacion: id de viaje inválido"))
		return
	}
	var body operclient.IncidenciaEntrada
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		escribirError(w, platformerrors.NewValidacion("operacion: cuerpo de la petición inválido: %v", err))
		return
	}
	var rol string
	if claims := auth.ClaimsFromContext(r.Context()); claims != nil {
		rol = claims.Rol
	}
	inc, err := m.viajes.AbrirIncidencia(r.Context(), id, body, rol)
	if err != nil {
		escribirError(w, err)
		return
	}
	escribirJSON(w, http.StatusCreated, inc)
}

// handleResolverIncidencia atiende PATCH /api/v1/viajes/{id}/incidencias/{iid}:
// cierra la condición INCIDENCIA (sin tocar viaje.estado) y publica
// viaje.condicion_cerrada. SOLO supervisor o administrador (un operador que abrió
// no puede resolver). Lee id/iid con r.PathValue.
func (m *Module) handleResolverIncidencia(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		escribirError(w, platformerrors.NewValidacion("operacion: id de viaje inválido"))
		return
	}
	iid, err := uuid.Parse(r.PathValue("iid"))
	if err != nil {
		escribirError(w, platformerrors.NewValidacion("operacion: id de incidencia inválido"))
		return
	}
	var body operclient.ResolucionIncidenciaEntrada
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		escribirError(w, platformerrors.NewValidacion("operacion: cuerpo de la petición inválido: %v", err))
		return
	}
	var rol string
	if claims := auth.ClaimsFromContext(r.Context()); claims != nil {
		rol = claims.Rol
	}
	inc, err := m.viajes.ResolverIncidencia(r.Context(), id, iid, body, rol)
	if err != nil {
		escribirError(w, err)
		return
	}
	escribirJSON(w, http.StatusOK, inc)
}

// handleAbrirEstadia atiende POST /api/v1/viajes/{id}/estadias: lee el motivo y el
// eje de autorización (EstadiaEntrada) y delega en viajes, que abre la estadía
// fijando inicio = ahora, sin tocar viaje.estado. 201 Created.
func (m *Module) handleAbrirEstadia(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		escribirError(w, platformerrors.NewValidacion("operacion: id de viaje inválido"))
		return
	}
	var body operclient.EstadiaEntrada
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		escribirError(w, platformerrors.NewValidacion("operacion: cuerpo de la petición inválido: %v", err))
		return
	}
	est, err := m.abrirEstadia(r.Context(), id, body)
	if err != nil {
		escribirError(w, err)
		return
	}
	escribirJSON(w, http.StatusCreated, est)
}

func (m *Module) abrirEstadia(ctx context.Context, id operclient.Id, body operclient.EstadiaEntrada) (*operclient.Estadia, error) {
	if err := exigirFacultad(ctx, "abrirEstadia"); err != nil {
		return nil, err
	}
	return m.viajes.AbrirEstadia(ctx, id, body)
}

// handleCerrarEstadia atiende PATCH /api/v1/viajes/{id}/estadias/{eid}: cierra la
// estadía abierta fijando cierre = ahora (cuerpo vacío, CierreEstadiaEntrada), sin
// tocar viaje.estado. Lee id/eid con r.PathValue.
func (m *Module) handleCerrarEstadia(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		escribirError(w, platformerrors.NewValidacion("operacion: id de viaje inválido"))
		return
	}
	eid, err := uuid.Parse(r.PathValue("eid"))
	if err != nil {
		escribirError(w, platformerrors.NewValidacion("operacion: id de estadía inválido"))
		return
	}
	// El cuerpo es vacío por contrato; no se decodifica nada de él.
	est, err := m.cerrarEstadia(r.Context(), id, eid)
	if err != nil {
		escribirError(w, err)
		return
	}
	escribirJSON(w, http.StatusOK, est)
}

func (m *Module) cerrarEstadia(ctx context.Context, id, eid operclient.Id) (*operclient.Estadia, error) {
	if err := exigirFacultad(ctx, "cerrarEstadia"); err != nil {
		return nil, err
	}
	return m.viajes.CerrarEstadia(ctx, id, eid)
}

// handleListarEstadias atiende GET /api/v1/viajes/{id}/estadias: lee el cursor
// opcional de la query y delega en viajes, que devuelve las estadías en orden de
// ocurrencia. La duración NO viene en la respuesta: se deriva de inicio/cierre.
func (m *Module) handleListarEstadias(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		escribirError(w, platformerrors.NewValidacion("operacion: id de viaje inválido"))
		return
	}
	var params operclient.ListarEstadiasParams
	if c := r.URL.Query().Get("cursor"); c != "" {
		cur := operclient.Cursor(c)
		params.Cursor = &cur
	}
	pag, err := m.viajes.ListarEstadias(r.Context(), id, params)
	if err != nil {
		escribirError(w, err)
		return
	}
	escribirJSON(w, http.StatusOK, pag)
}

// handleRegistrarDescarga atiende POST /api/v1/viajes/{id}/descargas
// (registrarDescargaViaje, AI27-80): deja el rastro de auditoría de la descarga
// del expediente y responde el Viaje descargado. No tiene cuerpo. El actor (quién
// descargó) sale de los claims del token; el viaje, de {id}. El registro se
// escribe con el rol dueño op_auditoria vía el interceptor, append-only.
func (m *Module) handleRegistrarDescarga(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		escribirError(w, platformerrors.NewValidacion("operacion: id de viaje inválido"))
		return
	}
	var actor string
	if claims := auth.ClaimsFromContext(r.Context()); claims != nil {
		actor = claims.Subject
	}
	v, err := m.descargas.Registrar(r.Context(), id, actor)
	if err != nil {
		escribirError(w, err)
		return
	}
	escribirJSON(w, http.StatusOK, v)
}

// handleListarAdjuntos atiende GET /api/v1/viajes/{id}/adjuntos: devuelve los
// metadatos de la evidencia del viaje, sin bytes. No pagina en V1 (DT-08).
func (m *Module) handleListarAdjuntos(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		escribirError(w, platformerrors.NewValidacion("operacion: id de viaje inválido"))
		return
	}
	pag, err := m.adjuntos.Listar(r.Context(), id)
	if err != nil {
		escribirError(w, err)
		return
	}
	escribirJSON(w, http.StatusOK, pag)
}

// handleCrearIntencionSubidaAdjunto atiende POST
// /api/v1/viajes/{id}/adjuntos/intenciones-subida: inserta la metadata del
// adjunto (estado_escaneo 'pendiente'), audita el acceso y devuelve la URL de
// subida de vida corta. Los bytes no pasan por operacion. 201.
func (m *Module) handleCrearIntencionSubidaAdjunto(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		escribirError(w, platformerrors.NewValidacion("operacion: id de viaje inválido"))
		return
	}
	var body operclient.IntencionSubidaAdjuntoEntrada
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		escribirError(w, platformerrors.NewValidacion("operacion: cuerpo de la petición inválido: %v", err))
		return
	}
	var actor string
	if claims := auth.ClaimsFromContext(r.Context()); claims != nil {
		actor = claims.Subject
	}
	intencion, err := m.adjuntos.CrearIntencionSubida(r.Context(), id, body, actor)
	if err != nil {
		escribirError(w, err)
		return
	}
	escribirJSON(w, http.StatusCreated, intencion)
}

// handleDescargarAdjunto atiende GET /api/v1/viajes/{id}/adjuntos/{aid}/descarga:
// autoriza la descarga de un adjunto existente, audita el acceso y devuelve la
// URL de descarga de vida corta. Un adjunto inexistente da 404 antes de firmar.
func (m *Module) handleDescargarAdjunto(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		escribirError(w, platformerrors.NewValidacion("operacion: id de viaje inválido"))
		return
	}
	aid, err := uuid.Parse(r.PathValue("aid"))
	if err != nil {
		escribirError(w, platformerrors.NewValidacion("operacion: id de adjunto inválido"))
		return
	}
	var actor string
	if claims := auth.ClaimsFromContext(r.Context()); claims != nil {
		actor = claims.Subject
	}
	descarga, err := m.adjuntos.Descargar(r.Context(), id, aid, actor)
	if err != nil {
		escribirError(w, err)
		return
	}
	escribirJSON(w, http.StatusOK, descarga)
}

// escribirJSON serializa v como respuesta JSON con el status dado.
func escribirJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// escribirError traduce un error de la taxonomía de la plataforma al Error del
// contrato y a su status HTTP, reusando el mapeo de la plataforma. El código de
// máquina sale de CodigoDe: el Codigo específico del error si lo trae (p. ej.
// cierre_anticipado_requiere_incidencia), si no el genérico de la categoría.
func escribirError(w http.ResponseWriter, err error) {
	cat := platformerrors.AsCategory(err)
	escribirJSON(w, cat.HTTPStatus(), operclient.Error{Codigo: platformerrors.CodigoDe(err), Mensaje: err.Error()})
}

// Workers devuelve los workers embebidos (ADR 29 §6): UN publisher de outbox,
// el del esquema `viajes` —que lleva todos los eventos viaje.* (ADR 35, DEC-068),
// incluidos viaje.asignado/reasignado que asignacion escribe ahí— más los dos
// consumidores durables V1 (catalogo.actualizado, sesion.revocada). asignacion,
// bitacora y auditoria no tienen outbox ni worker. Cada worker usa el rol y pool
// de su módulo; ninguno accede a varios esquemas.
//
// Los dos consumidores deduplican por evento_id EN MEMORIA (ADR 34, DEC-067): su
// efecto es en memoria (invalidar caché / proyección de revocación reconstruida
// desde snapshot, ADR 26), así que no hay tabla inbox_evento.
//
// Hoy arranca el relay de viajes.outbox cuando la raíz inyectó el BusPublisher
// (bus/memory en desarrollo; broker real en espera de ADR 32), con el mismo
// BusPublisher el relay de roster.outbox y el worker que republica al arrancar el
// estado de cada unidad como unidad.cambiada (E2-T12, DEC-163 #16), más el consumidor
// durable de catalogo.actualizado cuando la raíz inyectó el Subscriber (E5-T5):
// invalida la caché en proceso de aptitud. El consumidor durable de
// sesion.revocada sigue por el canal de difusión (Broadcaster), no por el
// Subscriber. Con Subscriber también arranca el de alcance.cambiado (DEC-149
// #20), cuyo efecto es durable en viajes.alcance_sujeto e idempotente por
// construcción (snapshot ordenado por cambiado_en); con Deps.Alcances va
// envuelto por la reconstrucción y su Ready es not-ready hasta converger. Sin
// BusPublisher ni Subscriber ni Broadcaster, la lista va vacía (arranque
// standalone sin bus).
func (m *Module) Workers() []worker.Worker {
	var ws []worker.Worker
	if m.relay != nil {
		ws = append(ws, m.relay)
	}
	if m.relayRoster != nil {
		ws = append(ws, m.relayRoster, m.republicacionRoster)
	}
	if m.relaySolicitudes != nil {
		ws = append(ws, m.relaySolicitudes)
	}
	if m.vencimiento != nil {
		ws = append(ws, m.vencimiento)
	}
	if m.consumidor != nil {
		ws = append(ws, m.consumidor)
	}
	if m.consumidorCatalogos != nil {
		ws = append(ws, m.consumidorCatalogos)
	}
	if m.consumidorEmergencia != nil {
		ws = append(ws, m.consumidorEmergencia)
	}
	if m.consumidorAlcance != nil {
		ws = append(ws, m.consumidorAlcance)
	}
	if m.consumidorSinSenal != nil {
		ws = append(ws, m.consumidorSinSenal)
	}
	return ws
}

// Consultas expone los casos de uso que bff consume en proceso (arista síncrona
// entrante, tabla de servicios de 00). Tipada solo con tipos de
// pf-pkg-contracts, nunca con tipos de internal/.
func (m *Module) Consultas() ConsultasAPI {
	return &consultas{m: m}
}

// ConsultasAPI es la superficie síncrona de operacion. Cada método corresponde
// 1:1 a un operationId presente en operacion.yaml de la versión fijada (00
// regla 6): crearViaje, listarViajes y obtenerViaje. Su forma es exactamente el
// puerto que bff declara (bff.OperacionPort): crear un viaje, listar por alcance
// y leer el detalle para la composición de hitos (ADR 27).
//
// obtenerViaje devuelve ViajeDetalle (no Viaje): bff compone los hitos a partir
// del detalle, que incluye las condiciones activas (E2-T2/E2-T3). La transición
// SÍ: bff reenvía transicionarViaje (portal E9-T7, panel E8-T14) y en core esa
// arista va en proceso. Con bff como única puerta pública, también entra el flujo
// interno del panel (ETA, asignación, bitácora, incidencias, estadías).
//
// SCAFFOLD: el servicio de dominio todavía no existe, así que los tres métodos
// devuelven "no implementado" en runtime. La fachada fija la FORMA tipada con el
// contrato para que core cablee el adaptador en proceso con paridad I3; la
// lógica real se agrega con los casos de uso de viajes/asignacion.
type ConsultasAPI interface {
	CrearViaje(ctx context.Context, body operclient.CrearViajeEntrada) (*operclient.Viaje, error)
	ListarViajes(ctx context.Context, params operclient.ListarViajesParams) (*operclient.PaginaViajes, error)
	ObtenerViaje(ctx context.Context, id operclient.Id) (*operclient.ViajeDetalle, error)
	// ListarBitacora, ConsultarAuditoria y RegistrarDescargaViaje sostienen la
	// composición del expediente de descarga de UN viaje (E6-T3, ADR 27): bff
	// agota las páginas de bitácora y auditoría y deja el rastro de la descarga.
	ListarBitacora(ctx context.Context, id operclient.Id, params operclient.ListarBitacoraParams) (*operclient.PaginaBitacora, error)
	ConsultarAuditoria(ctx context.Context, id operclient.Id, params operclient.ConsultarAuditoriaParams) (*operclient.PaginaAuditoria, error)
	RegistrarDescargaViaje(ctx context.Context, id operclient.Id) (*operclient.Viaje, error)
	// TransicionarViaje es la transición que bff reenvía (E9-T7/E8-T14); mismo caso de
	// uso que POST /api/v1/viajes/{id}/transiciones (I3).
	TransicionarViaje(ctx context.Context, id operclient.Id, body operclient.TransicionEntrada) (*operclient.Viaje, error)
	// Flujo interno del panel que bff reenvía (bff como única puerta pública):
	// mismos casos de uso que las rutas HTTP de Routes (I3).
	FijarEta(ctx context.Context, id operclient.Id, body operclient.EtaEntrada) (*operclient.Viaje, error)
	AsignarRecursos(ctx context.Context, id operclient.Id, body operclient.AsignacionEntrada) (*operclient.Asignacion, error)
	RegistrarEntradaBitacora(ctx context.Context, id operclient.Id, body operclient.EntradaBitacoraEntrada) (*operclient.EntradaBitacora, error)
	AbrirIncidencia(ctx context.Context, id operclient.Id, body operclient.IncidenciaEntrada) (*operclient.Incidencia, error)
	ResolverIncidencia(ctx context.Context, id, iid operclient.Id, body operclient.ResolucionIncidenciaEntrada) (*operclient.Incidencia, error)
	ListarEstadias(ctx context.Context, id operclient.Id, params operclient.ListarEstadiasParams) (*operclient.PaginaEstadias, error)
	AbrirEstadia(ctx context.Context, id operclient.Id, body operclient.EstadiaEntrada) (*operclient.Estadia, error)
	CerrarEstadia(ctx context.Context, id, eid operclient.Id) (*operclient.Estadia, error)
	// Evidencia del viaje (E6-T4). bff las proxea por HTTP; core las cablea en
	// proceso con paridad I3. Los bytes no pasan por operacion: subida y descarga
	// usan la URL de vida corta del almacenamiento de objetos. El actor sale de
	// los claims del ctx, igual que RegistrarDescargaViaje.
	ListarAdjuntos(ctx context.Context, id operclient.Id) (*operclient.PaginaAdjuntos, error)
	CrearIntencionSubidaAdjunto(ctx context.Context, id operclient.Id, body operclient.IntencionSubidaAdjuntoEntrada) (*operclient.IntencionSubidaAdjunto, error)
	DescargarAdjunto(ctx context.Context, id, aid operclient.Id) (*operclient.DescargaAdjunto, error)
	// ObtenerAsignacion lee la escolta vigente del viaje para el detalle de
	// Reacción (E8-T18). Solo audiencia Interno.
	ObtenerAsignacion(ctx context.Context, id operclient.Id) (*operclient.EscoltaVigente, error)
	// ListarUnidades lee una página del roster para asignar la escolta (E8-T10).
	// Solo jefe_operativo y administrador (DEC-060 #1); otro rol, 403.
	ListarUnidades(ctx context.Context, params operclient.ListarUnidadesParams) (*operclient.PaginaUnidades, error)
	// CrearUnidad, ObtenerUnidad y ModificarUnidad arman el roster (E8-T21,
	// DEC-142). Solo jefe_operativo y administrador; otro rol interno 403, el
	// Cliente 404. Rechazos 409 con código: vehiculo_en_otra_unidad,
	// custodio_en_otra_unidad y (al modificar) unidad_con_reserva_vigente.
	// cliente_id (DEC-149 #2): 400 si no existe o está inactivo en catalogos. En
	// ModificarUnidad, ClienteId nil no toca el cliente y &uuid.Nil lo quita:
	// quien recibe el JSON traduce `"cliente_id": null` a &uuid.Nil antes de
	// llamar (el tipo generado no distingue null de ausente).
	CrearUnidad(ctx context.Context, body operclient.UnidadEntrada) (*operclient.Unidad, error)
	ObtenerUnidad(ctx context.Context, id operclient.Id) (*operclient.Unidad, error)
	ModificarUnidad(ctx context.Context, id operclient.Id, body operclient.UnidadModificacion) (*operclient.Unidad, error)
	// CompletarFechaHora fija fecha_hora_servicio antes de aprobar (E8-T9). Solo
	// jefe_operativo y administrador (DEC-060 #1); 409 viaje_en_estado_terminal.
	CompletarFechaHora(ctx context.Context, id operclient.Id, body operclient.FechaHoraEntrada) (*operclient.Viaje, error)
	// ListarIncidencias es el histórico de incidencias del viaje, abiertas y
	// resueltas (E8-T13). Solo audiencia Interno; el Cliente recibe 404.
	ListarIncidencias(ctx context.Context, id operclient.Id, params operclient.ListarIncidenciasParams) (*operclient.PaginaIncidencias, error)
	// ObtenerFicha y GuardarFicha leen y editan por partes la ficha técnica
	// (E8-T12, DEC-104). Leer: solo audiencia Interno (Cliente 404). Guardar:
	// monitorista, supervisor, coordinador y administrador (DEC-060 #2); otro
	// rol, 403. En GuardarFicha, Tracto nil no toca el tracto y un Tracto sin
	// ningún campo (&Tracto{}) lo borra: quien recibe el JSON traduce
	// `"tracto": null` a &Tracto{} antes de llamar.
	ObtenerFicha(ctx context.Context, id operclient.Id) (*operclient.FichaTecnica, error)
	GuardarFicha(ctx context.Context, id operclient.Id, body operclient.FichaTecnicaEntrada) (*operclient.FichaTecnica, error)
	// Solicitudes (V2, ADR 38 y 39, DEC-148): los mismos 12 métodos y firmas que
	// declara bff.OperacionPort; mismos casos de uso que las rutas HTTP (I3). El
	// actor sale de los claims del ctx. Errores de dominio con el `codigo` del
	// contrato: transicion_no_permitida, fecha_pago_fuera_de_vigencia,
	// fecha_hora_servicio_requerida, y fecha_hora_servicio_pasada (aprobar; pendiente de
	// documentar en el contrato). Para el jefe operativo `cotizacion` y `pago` nulos
	// significan ocultos (DEC-148 #67), no "sin cotizar". 503 si la raíz no inyectó el pool de op_solicitudes.
	CrearSolicitud(ctx context.Context, body operclient.CrearSolicitudEntrada) (*operclient.Solicitud, error)
	ListarSolicitudes(ctx context.Context, params operclient.ListarSolicitudesParams) (*operclient.PaginaSolicitudes, error)
	ObtenerSolicitud(ctx context.Context, id operclient.Id) (*operclient.Solicitud, error)
	ListarHistoricoSolicitud(ctx context.Context, id operclient.Id) (*operclient.HistoricoSolicitud, error)
	CotizarSolicitud(ctx context.Context, id operclient.Id, body operclient.CotizacionEntrada) (*operclient.Solicitud, error)
	ReprogramarSolicitud(ctx context.Context, id operclient.Id, body operclient.ReprogramacionEntrada) (*operclient.Solicitud, error)
	RechazarCotizacion(ctx context.Context, id operclient.Id, body operclient.AccionClienteEntrada) (*operclient.Solicitud, error)
	CancelarSolicitud(ctx context.Context, id operclient.Id, body operclient.AccionClienteEntrada) (*operclient.Solicitud, error)
	ConfirmarPago(ctx context.Context, id operclient.Id, body operclient.PagoEntrada) (*operclient.Solicitud, error)
	RevertirPago(ctx context.Context, id operclient.Id, body operclient.MotivoEntrada) (*operclient.Solicitud, error)
	AprobarSolicitud(ctx context.Context, id operclient.Id) (*operclient.Solicitud, error)
	RechazarSolicitud(ctx context.Context, id operclient.Id, body operclient.MotivoEntrada) (*operclient.Solicitud, error)
}

type consultas struct {
	m *Module
}

func (c *consultas) CrearViaje(ctx context.Context, body operclient.CrearViajeEntrada) (*operclient.Viaje, error) {
	// Solo Operación crea viajes, siempre en APROBADO (ADR 38); el rol viaja en
	// los claims del token, que el middleware inyecta en el ctx (en core, vía bff).
	claims := auth.ClaimsFromContext(ctx)
	if claims == nil {
		return nil, platformerrors.NewNoAutorizado("operacion: crearViaje sin claims en el contexto")
	}
	return c.m.viajes.Crear(ctx, body, claims.Rol)
}

// ListarViajes acota la lista al alcance del llamante (DEC-149): Cliente, su
// tenant; jefe_operativo y administrador, todos; monitoreo, sus clientes
// efectivos (filtro en la consulta, no en memoria: el cursor
// sigue siendo correcto); ejecutivo, reaccion y un rol desconocido, 403. Sin
// claims (llamada de sistema en core) no se acota.
func (c *consultas) ListarViajes(ctx context.Context, params operclient.ListarViajesParams) (*operclient.PaginaViajes, error) {
	if tenant, ok := tenantDeCliente(ctx); ok {
		return c.m.viajes.ListarDeCliente(ctx, params, tenant)
	}
	claims := auth.ClaimsFromContext(ctx)
	if claims == nil {
		return c.m.viajes.Listar(ctx, params)
	}
	switch alcance.Para(claims.Rol, alcance.Lista) {
	case alcance.Todos:
		return c.m.viajes.Listar(ctx, params)
	case alcance.PorClientes:
		clientes, err := c.m.alcance.Clientes(ctx, claims.Subject)
		if err != nil {
			return nil, err
		}
		return c.m.viajes.ListarDeClientes(ctx, params, clientes)
	}
	return nil, platformerrors.NewProhibido("operacion: el rol %q no lista viajes", claims.Rol)
}

// ObtenerViaje aplica el alcance del viaje (exigirAlcance: monitoreo fuera de
// alcance 404, ejecutivo 403, reaccion lee su caso) y acota el detalle al viaje
// del propio cliente (tenant == cliente_id, DEC-112). Un viaje ajeno responde
// 404, no 403, para no confirmar que existe (DEC-132).
func (c *consultas) ObtenerViaje(ctx context.Context, id operclient.Id) (*operclient.ViajeDetalle, error) {
	if err := c.m.exigirAlcance(ctx, id, alcance.Caso); err != nil {
		return nil, err
	}
	det, err := c.m.viajes.Obtener(ctx, id)
	if err != nil {
		return nil, err
	}
	if tenant, ok := tenantDeCliente(ctx); ok && (det.Viaje.ClienteId == nil || det.Viaje.ClienteId.String() != tenant) {
		return nil, platformerrors.NewNoEncontrado("operacion: viaje %s no encontrado", id)
	} else if ok {
		// DEC-166 #8: el cliente no ve SIN_SENAL. Se quita aquí y no solo en bff.
		det.CondicionesActivas = slices.DeleteFunc(det.CondicionesActivas, func(c operclient.CondicionAbierta) bool {
			return c.Tipo == operclient.SINSENAL
		})
	}
	return det, nil
}

// tenantDeCliente devuelve el tenant del actor y true si su audiencia es Cliente.
// Sin claims (llamadas de sistema dentro de core) no se acota.
func tenantDeCliente(ctx context.Context) (string, bool) {
	claims := auth.ClaimsFromContext(ctx)
	if claims == nil || claims.Audiencia != auth.AudienciaCliente {
		return "", false
	}
	return claims.TenantID, true
}

// ListarBitacora reenvía al caso de uso de bitácora (mismo que el handler HTTP,
// I3). El cursor ya viene armado en params.
func (c *consultas) ListarBitacora(ctx context.Context, id operclient.Id, params operclient.ListarBitacoraParams) (*operclient.PaginaBitacora, error) {
	if err := c.m.exigirAlcance(ctx, id, alcance.Subrecurso); err != nil {
		return nil, err
	}
	return c.m.bitacora.ListarBitacora(ctx, id, params)
}

// ConsultarAuditoria reenvía al servicio de consulta de auditoría (op_auditoria).
func (c *consultas) ConsultarAuditoria(ctx context.Context, id operclient.Id, params operclient.ConsultarAuditoriaParams) (*operclient.PaginaAuditoria, error) {
	if err := c.m.exigirAlcance(ctx, id, alcance.Subrecurso); err != nil {
		return nil, err
	}
	return c.m.auditoriaConsulta.Consultar(ctx, id, params)
}

// RegistrarDescargaViaje deja el rastro de la descarga y devuelve el Viaje. El
// actor sale de los claims del ctx (igual que el handler HTTP, I3); nil-safe:
// sin claims el actor queda vacío (autor_id NULL), no es error.
func (c *consultas) RegistrarDescargaViaje(ctx context.Context, id operclient.Id) (*operclient.Viaje, error) {
	if err := c.m.exigirAlcance(ctx, id, alcance.Subrecurso); err != nil {
		return nil, err
	}
	var actor string
	if claims := auth.ClaimsFromContext(ctx); claims != nil {
		actor = claims.Subject
	}
	return c.m.descargas.Registrar(ctx, id, actor)
}

// TransicionarViaje delega en el mismo caso de uso que handleTransicionar (I3).
// Rol, audiencia y tenant salen de los claims del ctx igual que en HTTP. Sin
// claims es error: la guarda del cierre exige el rol y el aislamiento de cliente
// la audiencia/tenant, y un actor vacío no debe pasar como si fuera interno.
func (c *consultas) TransicionarViaje(ctx context.Context, id operclient.Id, body operclient.TransicionEntrada) (*operclient.Viaje, error) {
	if err := c.m.exigirAlcance(ctx, id, alcance.Subrecurso); err != nil {
		return nil, err
	}
	claims := auth.ClaimsFromContext(ctx)
	if claims == nil {
		return nil, platformerrors.NewNoAutorizado("operacion: transicionarViaje sin claims en el contexto")
	}
	return c.m.viajes.Transicionar(ctx, id, body, claims.Rol, string(claims.Audiencia), claims.TenantID, claims.Subject)
}

// ObtenerAsignacion comparte la guarda y el caso de uso con
// handleObtenerAsignacion (I3).
func (c *consultas) ObtenerAsignacion(ctx context.Context, id operclient.Id) (*operclient.EscoltaVigente, error) {
	if err := c.m.exigirAlcance(ctx, id, alcance.Caso); err != nil {
		return nil, err
	}
	return c.m.escolta(ctx, id)
}

// ListarAdjuntos reenvía al mismo caso de uso que handleListarAdjuntos (I3).
func (c *consultas) ListarAdjuntos(ctx context.Context, id operclient.Id) (*operclient.PaginaAdjuntos, error) {
	if err := c.m.exigirAlcance(ctx, id, alcance.Subrecurso); err != nil {
		return nil, err
	}
	return c.m.adjuntos.Listar(ctx, id)
}

// CrearIntencionSubidaAdjunto reenvía al caso de uso (I3). El actor sale de los
// claims del ctx; nil-safe: sin claims el actor queda vacío (autor del rastro
// NULL), no es error, igual que RegistrarDescargaViaje.
func (c *consultas) CrearIntencionSubidaAdjunto(ctx context.Context, id operclient.Id, body operclient.IntencionSubidaAdjuntoEntrada) (*operclient.IntencionSubidaAdjunto, error) {
	if err := c.m.exigirAlcance(ctx, id, alcance.Subrecurso); err != nil {
		return nil, err
	}
	var actor string
	if claims := auth.ClaimsFromContext(ctx); claims != nil {
		actor = claims.Subject
	}
	return c.m.adjuntos.CrearIntencionSubida(ctx, id, body, actor)
}

// DescargarAdjunto reenvía al caso de uso (I3). El actor sale de los claims del ctx.
func (c *consultas) DescargarAdjunto(ctx context.Context, id, aid operclient.Id) (*operclient.DescargaAdjunto, error) {
	if err := c.m.exigirAlcance(ctx, id, alcance.Subrecurso); err != nil {
		return nil, err
	}
	var actor string
	if claims := auth.ClaimsFromContext(ctx); claims != nil {
		actor = claims.Subject
	}
	return c.m.adjuntos.Descargar(ctx, id, aid, actor)
}

// FijarEta comparte la facultad y el caso de uso con handleFijarEta (I3).
func (c *consultas) FijarEta(ctx context.Context, id operclient.Id, body operclient.EtaEntrada) (*operclient.Viaje, error) {
	if err := c.m.exigirAlcance(ctx, id, alcance.Subrecurso); err != nil {
		return nil, err
	}
	return c.m.fijarEta(ctx, id, body)
}

// AsignarRecursos comparte la facultad y el caso de uso con handleAsignar (I3).
func (c *consultas) AsignarRecursos(ctx context.Context, id operclient.Id, body operclient.AsignacionEntrada) (*operclient.Asignacion, error) {
	if err := c.m.exigirAlcance(ctx, id, alcance.Subrecurso); err != nil {
		return nil, err
	}
	return c.m.asignar(ctx, id, body)
}

// RegistrarEntradaBitacora comparte la facultad y el caso de uso con handleRegistrarBitacora (I3).
func (c *consultas) RegistrarEntradaBitacora(ctx context.Context, id operclient.Id, body operclient.EntradaBitacoraEntrada) (*operclient.EntradaBitacora, error) {
	if err := c.m.exigirAlcance(ctx, id, alcance.Subrecurso); err != nil {
		return nil, err
	}
	return c.m.registrarEntradaBitacora(ctx, id, body)
}

// AbrirIncidencia delega en el mismo caso de uso que handleAbrirIncidencia (I3);
// el rol del actor decide si puede abrirla.
func (c *consultas) AbrirIncidencia(ctx context.Context, id operclient.Id, body operclient.IncidenciaEntrada) (*operclient.Incidencia, error) {
	if err := c.m.exigirAlcance(ctx, id, alcance.Subrecurso); err != nil {
		return nil, err
	}
	claims := auth.ClaimsFromContext(ctx)
	if claims == nil {
		return nil, platformerrors.NewNoAutorizado("operacion: abrirIncidencia sin claims en el contexto")
	}
	return c.m.viajes.AbrirIncidencia(ctx, id, body, claims.Rol)
}

// ResolverIncidencia delega en el mismo caso de uso que handleResolverIncidencia
// (I3); solo supervisor o administrador la resuelven.
func (c *consultas) ResolverIncidencia(ctx context.Context, id, iid operclient.Id, body operclient.ResolucionIncidenciaEntrada) (*operclient.Incidencia, error) {
	if err := c.m.exigirAlcance(ctx, id, alcance.Subrecurso); err != nil {
		return nil, err
	}
	claims := auth.ClaimsFromContext(ctx)
	if claims == nil {
		return nil, platformerrors.NewNoAutorizado("operacion: resolverIncidencia sin claims en el contexto")
	}
	return c.m.viajes.ResolverIncidencia(ctx, id, iid, body, claims.Rol)
}

// ListarEstadias delega en el mismo caso de uso que handleListarEstadias (I3).
func (c *consultas) ListarEstadias(ctx context.Context, id operclient.Id, params operclient.ListarEstadiasParams) (*operclient.PaginaEstadias, error) {
	if err := c.m.exigirAlcance(ctx, id, alcance.Subrecurso); err != nil {
		return nil, err
	}
	return c.m.viajes.ListarEstadias(ctx, id, params)
}

// AbrirEstadia comparte la facultad y el caso de uso con handleAbrirEstadia (I3).
func (c *consultas) AbrirEstadia(ctx context.Context, id operclient.Id, body operclient.EstadiaEntrada) (*operclient.Estadia, error) {
	if err := c.m.exigirAlcance(ctx, id, alcance.Subrecurso); err != nil {
		return nil, err
	}
	return c.m.abrirEstadia(ctx, id, body)
}

// CerrarEstadia comparte la facultad y el caso de uso con handleCerrarEstadia (I3).
func (c *consultas) CerrarEstadia(ctx context.Context, id, eid operclient.Id) (*operclient.Estadia, error) {
	if err := c.m.exigirAlcance(ctx, id, alcance.Subrecurso); err != nil {
		return nil, err
	}
	return c.m.cerrarEstadia(ctx, id, eid)
}

// ListarUnidades comparte la facultad y el caso de uso con handleListarUnidades (I3).
func (c *consultas) ListarUnidades(ctx context.Context, params operclient.ListarUnidadesParams) (*operclient.PaginaUnidades, error) {
	return c.m.unidades(ctx, params)
}

// CrearUnidad comparte la facultad y el caso de uso con handleCrearUnidad (I3).
func (c *consultas) CrearUnidad(ctx context.Context, body operclient.UnidadEntrada) (*operclient.Unidad, error) {
	return c.m.crearUnidad(ctx, body)
}

// ObtenerUnidad comparte la facultad y el caso de uso con handleObtenerUnidad (I3).
func (c *consultas) ObtenerUnidad(ctx context.Context, id operclient.Id) (*operclient.Unidad, error) {
	return c.m.obtenerUnidad(ctx, id)
}

// ModificarUnidad comparte la facultad y el caso de uso con handleModificarUnidad (I3).
func (c *consultas) ModificarUnidad(ctx context.Context, id operclient.Id, body operclient.UnidadModificacion) (*operclient.Unidad, error) {
	return c.m.modificarUnidad(ctx, id, body)
}

// CompletarFechaHora comparte la facultad y el caso de uso con handleCompletarFechaHora (I3).
func (c *consultas) CompletarFechaHora(ctx context.Context, id operclient.Id, body operclient.FechaHoraEntrada) (*operclient.Viaje, error) {
	if err := c.m.exigirAlcance(ctx, id, alcance.Subrecurso); err != nil {
		return nil, err
	}
	return c.m.fechaHora(ctx, id, body)
}

// ListarIncidencias comparte la guarda y el caso de uso con handleListarIncidencias (I3).
func (c *consultas) ListarIncidencias(ctx context.Context, id operclient.Id, params operclient.ListarIncidenciasParams) (*operclient.PaginaIncidencias, error) {
	if err := c.m.exigirAlcance(ctx, id, alcance.Subrecurso); err != nil {
		return nil, err
	}
	return c.m.incidencias(ctx, id, params)
}

// ObtenerFicha comparte la guarda y el caso de uso con handleObtenerFicha (I3).
func (c *consultas) ObtenerFicha(ctx context.Context, id operclient.Id) (*operclient.FichaTecnica, error) {
	if err := c.m.exigirAlcance(ctx, id, alcance.Subrecurso); err != nil {
		return nil, err
	}
	return c.m.ficha(ctx, id)
}

// GuardarFicha comparte la facultad y el caso de uso con handleGuardarFicha (I3).
func (c *consultas) GuardarFicha(ctx context.Context, id operclient.Id, body operclient.FichaTecnicaEntrada) (*operclient.FichaTecnica, error) {
	if err := c.m.exigirAlcance(ctx, id, alcance.Subrecurso); err != nil {
		return nil, err
	}
	return c.m.guardarFicha(ctx, id, body)
}

// Fachada en proceso de las solicitudes: cada método comprueba que el módulo esté
// habilitado y delega en la misma fachada que usa la ruta HTTP (I3).

func (c *consultas) CrearSolicitud(ctx context.Context, body operclient.CrearSolicitudEntrada) (*operclient.Solicitud, error) {
	if err := c.m.solicitudesHabilitadas(); err != nil {
		return nil, err
	}
	return c.m.crearSolicitud(ctx, body)
}

func (c *consultas) ListarSolicitudes(ctx context.Context, params operclient.ListarSolicitudesParams) (*operclient.PaginaSolicitudes, error) {
	if err := c.m.solicitudesHabilitadas(); err != nil {
		return nil, err
	}
	return c.m.listarSolicitudes(ctx, params)
}

func (c *consultas) ObtenerSolicitud(ctx context.Context, id operclient.Id) (*operclient.Solicitud, error) {
	if err := c.m.solicitudesHabilitadas(); err != nil {
		return nil, err
	}
	return c.m.obtenerSolicitud(ctx, id)
}

func (c *consultas) ListarHistoricoSolicitud(ctx context.Context, id operclient.Id) (*operclient.HistoricoSolicitud, error) {
	if err := c.m.solicitudesHabilitadas(); err != nil {
		return nil, err
	}
	return c.m.listarHistoricoSolicitud(ctx, id)
}

func (c *consultas) CotizarSolicitud(ctx context.Context, id operclient.Id, body operclient.CotizacionEntrada) (*operclient.Solicitud, error) {
	if err := c.m.solicitudesHabilitadas(); err != nil {
		return nil, err
	}
	return c.m.cotizarSolicitud(ctx, id, body)
}

func (c *consultas) ReprogramarSolicitud(ctx context.Context, id operclient.Id, body operclient.ReprogramacionEntrada) (*operclient.Solicitud, error) {
	if err := c.m.solicitudesHabilitadas(); err != nil {
		return nil, err
	}
	return c.m.reprogramarSolicitud(ctx, id, body)
}

func (c *consultas) RechazarCotizacion(ctx context.Context, id operclient.Id, body operclient.AccionClienteEntrada) (*operclient.Solicitud, error) {
	if err := c.m.solicitudesHabilitadas(); err != nil {
		return nil, err
	}
	return c.m.rechazarCotizacion(ctx, id, body)
}

func (c *consultas) CancelarSolicitud(ctx context.Context, id operclient.Id, body operclient.AccionClienteEntrada) (*operclient.Solicitud, error) {
	if err := c.m.solicitudesHabilitadas(); err != nil {
		return nil, err
	}
	return c.m.cancelarSolicitud(ctx, id, body)
}

func (c *consultas) ConfirmarPago(ctx context.Context, id operclient.Id, body operclient.PagoEntrada) (*operclient.Solicitud, error) {
	if err := c.m.solicitudesHabilitadas(); err != nil {
		return nil, err
	}
	return c.m.confirmarPago(ctx, id, body)
}

func (c *consultas) RevertirPago(ctx context.Context, id operclient.Id, body operclient.MotivoEntrada) (*operclient.Solicitud, error) {
	if err := c.m.solicitudesHabilitadas(); err != nil {
		return nil, err
	}
	return c.m.revertirPago(ctx, id, body)
}

func (c *consultas) AprobarSolicitud(ctx context.Context, id operclient.Id) (*operclient.Solicitud, error) {
	if err := c.m.solicitudesHabilitadas(); err != nil {
		return nil, err
	}
	return c.m.aprobarSolicitud(ctx, id)
}

func (c *consultas) RechazarSolicitud(ctx context.Context, id operclient.Id, body operclient.MotivoEntrada) (*operclient.Solicitud, error) {
	if err := c.m.solicitudesHabilitadas(); err != nil {
		return nil, err
	}
	return c.m.rechazarSolicitud(ctx, id, body)
}
