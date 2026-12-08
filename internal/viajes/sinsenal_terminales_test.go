package viajes

import (
	"testing"

	"github.com/AI27-Tech/pf-pkg-contracts/packages/api-client-go/estados"
)

// Candado de la observación 1 de .scratch/semantic-review/operacion-122.md
// (DEC-166 #15). Transicionar solo cierra SIN_SENAL al pasar a CERRADO. Hoy
// CANCELADO_POR_CLIENTE no la cierra porque solo se alcanza desde estados previos
// al curso. Si una ola futura agrega una arista de un estado en curso a un estado
// terminal que no cierra la condición, la fila quedaría abierta para siempre:
// esta prueba falla y obliga a cerrarla (con GRANT para op_asignacion, si la
// cancelación corre en su tx) o a decidir otra cosa.
func TestTerminalDesdeEnCursoCierraSinSenal(t *testing.T) {
	// Debe coincidir con los estados que acepta AbrirSinSenal y con los destinos
	// para los que Transicionar llama a cerrarSinSenalPorTermino.
	enCurso := []estados.EstadoViaje{
		estados.EstadoEnEmbarque, estados.EstadoEnTransito, estados.EstadoEnDestino, estados.EstadoEnDescarga,
	}
	cierranSinSenal := map[estados.EstadoViaje]bool{estados.EstadoCerrado: true}

	aristas := 0
	for _, de := range enCurso {
		for _, a := range estados.EstadosViaje {
			if !a.EsTerminal() || !estados.PuedeTransicionar(de, a) {
				continue
			}
			aristas++
			if !cierranSinSenal[a] {
				t.Errorf("la arista %s -> %s termina un viaje en curso y no cierra SIN_SENAL", de, a)
			}
		}
	}
	if aristas == 0 {
		t.Fatal("no se encontró ninguna arista en curso -> terminal; la prueba perdió su referencia")
	}
}
