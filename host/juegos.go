package main

// Agregar juegos a «Jugar» desde el menú.
//
// El host busca los juegos instalados en la PC (en Linux: Steam, Lutris y Faugus; en
// Windows: Steam y Epic, ver juegosDelSistema en *_linux.go / *_windows.go) y, al elegir
// uno, lo suma a Sunshine como una app más que abre directo ese juego: sin Big Picture y
// sin quedarse en el launcher. También se puede sacar cualquier app de la lista.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

type juegoInstalado struct {
	ID      string `json:"id"`     // origen:código, por ejemplo «steam:1174180»
	Nombre  string `json:"nombre"` // el que va a tener en «Jugar»
	Origen  string `json:"origen"` // Steam, Lutris…
	EnLista string `json:"en_lista,omitempty"`

	cmd      string // lo que corre Sunshine y espera (el juego o su lanzador)…
	separado string // …o lo que lanza y suelta (Steam vuelve enseguida)
	firma    string // pedazo del comando que lo reconoce entre las apps de Sunshine
	cerrar   string // para cerrarJuego: «steam:<id>», «prefijo:<carpeta>» o «carpeta:<carpeta>»
	carpeta  string // donde está instalado (si se sabe)
}

// juegosInstalados: los de la PC, por origen y nombre, marcando los que ya están en la lista.
func juegosInstalados() []juegoInstalado {
	juegos := juegosDelSistema()
	apps := appsSunshine()
	for i := range juegos {
		juegos[i].EnLista = appQueLoAbre(juegos[i], apps)
	}
	sort.SliceStable(juegos, func(a, b int) bool {
		if juegos[a].Origen != juegos[b].Origen {
			return juegos[a].Origen < juegos[b].Origen
		}
		return strings.ToLower(juegos[a].Nombre) < strings.ToLower(juegos[b].Nombre)
	})
	return juegos
}

func appQueLoAbre(juego juegoInstalado, apps []appSunshine) string {
	for _, app := range apps {
		comandos := append([]string{app.Cmd}, app.Detached...)
		for _, comando := range comandos {
			if juego.firma != "" && strings.Contains(comando+" ", juego.firma+" ") {
				return app.Nombre
			}
		}
	}
	for _, app := range apps {
		if strings.EqualFold(app.Nombre, juego.Nombre) {
			return app.Nombre
		}
	}
	return ""
}

// agregarJuego suma el juego a Sunshine. Devuelve el nombre con el que quedó.
func agregarJuego(id string) (string, error) {
	var juego *juegoInstalado
	for _, j := range juegosInstalados() {
		if j.ID == id {
			juego = &j
			break
		}
	}
	if juego == nil {
		return "", &ErrorSunshine{404, "juego_no_encontrado"}
	}
	if juego.EnLista != "" {
		return "", &ErrorSunshine{409, "juego_ya_esta"}
	}
	app := map[string]any{
		"index": -1, "name": juego.Nombre, "image-path": "", "cmd": juego.cmd, "detached": []string{},
		"prep-cmd": preparacion(juego.cerrar), "auto-detach": true, "wait-all": true, "exit-timeout": 5,
		"elevated": false, "exclude-global-prep-cmd": false,
	}
	if juego.separado != "" {
		app["detached"] = []string{juego.separado}
	}
	_, err := sunshine.pedir("POST", "/api/apps", app)
	return juego.Nombre, err
}

// quitarJuego saca una app de Sunshine (y con eso, de «Jugar»). Sunshine las borra por
// su lugar en la lista, que es el de apps.json.
func quitarJuego(nombre string) error {
	dato, err := sunshine.pedir("GET", "/api/apps", nil)
	if err != nil {
		return err
	}
	apps, _ := lista(dato, "apps").([]any)
	for i, app := range apps {
		if m, ok := app.(map[string]any); ok && m["name"] == nombre {
			_, err := sunshine.pedir("DELETE", "/api/apps/"+strconv.Itoa(i), nil)
			return err
		}
	}
	return &ErrorSunshine{404, "juego_no_encontrado"}
}

// preparacion: lo que Sunshine corre antes del stream («do») y al terminar la sesión
// («undo»). El juego se cierra en los dos (como WoW: arranca de cero con la pantalla del
// stream y no queda abierto en la PC), si el sistema sabe cerrarlo. Y si la PC tiene los
// scripts del monitor virtual de CloudGaming (la del dueño), la pantalla toma el tamaño
// del celu, como en las demás apps.
func preparacion(cerrar string) []map[string]string {
	pasos := []map[string]string{}
	if cerrar != "" && puedeCerrarJuegos {
		if programa, err := os.Executable(); err == nil {
			comando := citar(programa) + " -cerrar-juego " + citar(cerrar)
			pasos = append(pasos, map[string]string{"do": comando, "undo": comando})
		}
	}
	if inicio, fin := scriptsMonitorVirtual(); inicio != "" {
		pasos = append(pasos, map[string]string{"do": inicio, "undo": fin})
	}
	return pasos
}

// citar: entre comillas si tiene espacios (Sunshine separa el comando por espacios).
func citar(texto string) string {
	if strings.ContainsAny(texto, " \t") {
		return `"` + texto + `"`
	}
	return texto
}

// --------------------------------------------------- pantalla de carga de la app
// Mientras la PC abre un juego, la app tapa el stream (ver Cargando en la app) y pregunta
// acá si el juego ya abrió: así no se ve Steam preparándolo ni el escritorio.

var (
	reCerrarJuego   = regexp.MustCompile(`-cerrar-juego\s+(?:"([^"]+)"|(\S+))`)
	reCerrarPrefijo = regexp.MustCompile(`cloudgaming-cerrar-prefijo\s+(?:"([^"]+)"|(\S+))`)
)

// juegoDeLaApp: cómo reconocer los procesos de una app de Sunshine, por lo que corre antes
// del stream: las agregadas desde el menú (-cerrar-juego), las de Lutris armadas a mano
// (cloudgaming-cerrar-prefijo) y WoW. "" si no se sabe (el escritorio, Big Picture…).
func juegoDeLaApp(app appSunshine) string {
	for _, crudo := range app.Prep {
		var paso struct {
			Do string `json:"do"`
		}
		if json.Unmarshal(crudo, &paso) != nil {
			continue
		}
		if m := reCerrarJuego.FindStringSubmatch(paso.Do); m != nil {
			return m[1] + m[2]
		}
		if m := reCerrarPrefijo.FindStringSubmatch(paso.Do); m != nil {
			return "prefijo:" + m[1] + m[2]
		}
		if strings.Contains(paso.Do, "cloudgaming-battlenet-de-cero") {
			return juegoBattlenet()
		}
	}
	return ""
}

// estadoDeLaApp: conocido = se sabe reconocer sus procesos; abierto = hay alguno;
// ventana = ya tiene una ventana en la pantalla.
func estadoDeLaApp(nombre string) map[string]bool {
	estado := map[string]bool{"conocido": false, "abierto": false, "ventana": false}
	for _, app := range appsSunshine() {
		if app.Nombre != nombre {
			continue
		}
		cual := juegoDeLaApp(app)
		if cual == "" || !puedeCerrarJuegos {
			return estado
		}
		pids := procesosDelJuego(cual)
		estado["conocido"] = true
		estado["abierto"] = len(pids) > 0
		estado["ventana"] = len(pids) > 0 && ventanaDelJuego(cual, pids)
		return estado
	}
	return estado
}

// --------------------------------------------------------------------- Steam

// Los «juegos» de Steam que en realidad son herramientas.
var reHerramientaSteam = regexp.MustCompile(`^(Proton\b|Steam Linux Runtime|Steamworks Common Redistributables|SteamVR\b)`)

var reVDF = regexp.MustCompile(`"([^"]+)"\s+"((?:[^"\\]|\\.)*)"`)

// leerVDF: las claves y valores de un archivo de Steam (el primero de cada clave).
func leerVDF(ruta string) (map[string]string, []string) {
	crudo, err := os.ReadFile(ruta)
	if err != nil {
		return nil, nil
	}
	datos := map[string]string{}
	rutas := []string{}
	for _, par := range reVDF.FindAllStringSubmatch(string(crudo), -1) {
		valor := strings.ReplaceAll(par[2], `\\`, `\`)
		if par[1] == "path" {
			rutas = append(rutas, valor)
		}
		if _, ya := datos[par[1]]; !ya {
			datos[par[1]] = valor
		}
	}
	return datos, rutas
}

// juegosSteam: los instalados en todas las bibliotecas de una instalación de Steam.
// lanzar arma el comando que abre un juego por su número.
func juegosSteam(raiz string, lanzar func(id string) string) []juegoInstalado {
	_, bibliotecas := leerVDF(filepath.Join(raiz, "steamapps", "libraryfolders.vdf"))
	vistas := map[string]bool{}
	vistos := map[string]bool{}
	juegos := []juegoInstalado{}
	for _, carpeta := range append([]string{raiz}, bibliotecas...) {
		if real, err := filepath.EvalSymlinks(carpeta); err == nil {
			carpeta = real
		}
		if vistas[carpeta] {
			continue
		}
		vistas[carpeta] = true
		manifiestos, _ := filepath.Glob(filepath.Join(carpeta, "steamapps", "appmanifest_*.acf"))
		for _, manifiesto := range manifiestos {
			datos, _ := leerVDF(manifiesto)
			id, nombre := datos["appid"], datos["name"]
			estado, _ := strconv.Atoi(datos["StateFlags"])
			// 4 = instalado entero (con 6 tiene además una actualización pendiente).
			if id == "" || nombre == "" || estado&4 == 0 || vistos[id] || reHerramientaSteam.MatchString(nombre) {
				continue
			}
			vistos[id] = true
			juego := juegoInstalado{
				ID: "steam:" + id, Nombre: nombre, Origen: "Steam",
				separado: lanzar(id), firma: "steam://rungameid/" + id, cerrar: "steam:" + id,
			}
			if datos["installdir"] != "" {
				juego.carpeta = filepath.Join(carpeta, "steamapps", "common", datos["installdir"])
			}
			juegos = append(juegos, juego)
		}
	}
	return juegos
}

func existe(ruta string) bool {
	_, err := os.Stat(ruta)
	return err == nil
}
