package main

import (
	"encoding/json"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Las mismas carpetas que el panel en Python: así se conservan las sesiones, el
// consumo de datos y los juegos recientes.
func lugaresDelSistema() lugares {
	casa, _ := os.UserHomeDir()
	config := os.Getenv("XDG_CONFIG_HOME")
	if config == "" {
		config = filepath.Join(casa, ".config")
	}
	estado := os.Getenv("XDG_STATE_HOME")
	if estado == "" {
		estado = filepath.Join(casa, ".local", "state")
	}
	return lugares{config: filepath.Join(config, "cloudgaming-panel"), estado: filepath.Join(estado, "cloudgaming-panel")}
}

// prepararRegistro: los mensajes van a la salida de error (systemd los guarda con la hora).
func prepararRegistro() {
	log.SetFlags(0)
}

func ocultarVentana(*exec.Cmd) {}

func programaTailscale() string {
	return "tailscale"
}

// dirSunshine: la carpeta de configuración de Sunshine (apps.json, sunshine.log): la
// común, o la del flatpak.
func dirSunshine() string {
	casa, _ := os.UserHomeDir()
	config := os.Getenv("XDG_CONFIG_HOME")
	if config == "" {
		config = filepath.Join(casa, ".config")
	}
	candidatas := []string{
		filepath.Join(config, "sunshine"),
		filepath.Join(casa, ".var", "app", "dev.lizardbyte.app.Sunshine", "config", "sunshine"),
	}
	for _, dir := range candidatas {
		if _, err := os.Stat(filepath.Join(dir, "sunshine.conf")); err == nil {
			return dir
		}
	}
	return candidatas[0]
}

// ----------------------------------------------------------------------- PC

func tiemposCPU() (inactivo, total uint64, ok bool) {
	crudo, err := os.ReadFile("/proc/stat")
	if err != nil {
		return 0, 0, false
	}
	campos := strings.Fields(strings.SplitN(string(crudo), "\n", 2)[0])
	if len(campos) < 6 {
		return 0, 0, false
	}
	for i, campo := range campos[1:] {
		v, err := strconv.ParseUint(campo, 10, 64)
		if err != nil {
			return 0, 0, false
		}
		total += v
		if i == 3 || i == 4 { // idle e iowait
			inactivo += v
		}
	}
	return inactivo, total, true
}

func memoria() (total, disponible int64) {
	crudo, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0, 0
	}
	disponible = -1
	for _, linea := range strings.Split(string(crudo), "\n") {
		clave, valor, ok := strings.Cut(linea, ":")
		campos := strings.Fields(valor)
		if !ok || len(campos) == 0 {
			continue
		}
		kb, _ := strconv.ParseInt(campos[0], 10, 64)
		switch clave {
		case "MemTotal":
			total = kb * 1024
		case "MemAvailable":
			disponible = kb * 1024
		}
	}
	if disponible < 0 {
		disponible = total
	}
	return total, disponible
}

func encendida() (float64, bool) {
	crudo, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0, false
	}
	campos := strings.Fields(string(crudo))
	if len(campos) == 0 {
		return 0, false
	}
	seg, err := strconv.ParseFloat(campos[0], 64)
	return seg, err == nil
}

// notificar: sale en la pantalla de la PC, que es la que se ve en el stream.
func notificar(titulo, texto string, urgente bool) {
	args := []string{"-a", "Panel CloudGaming", "-i", "network-cellular"}
	if urgente {
		args = append(args, "-u", "critical")
	}
	cmd := exec.Command("notify-send", append(args, titulo, texto)...)
	if cmd.Start() == nil {
		go cmd.Wait()
	}
}

// Las unidades de usuario con las que suele andar Sunshine (la de Bazzite y Homebrew, y
// la de los paquetes de las distros).
var unidadesSunshine = []string{"app-dev.lizardbyte.app.Sunshine.service", "sunshine.service"}

func reiniciarSunshine() {
	for _, unidad := range unidadesSunshine {
		if codigo, _ := correr(5*time.Second, "systemctl", "--user", "cat", unidad); codigo == 0 {
			correr(30*time.Second, "systemctl", "--user", "restart", unidad)
			return
		}
	}
	log.Printf("no encuentro la unidad de Sunshine para reiniciarlo")
}

var reFuenteGnome = regexp.MustCompile(`\('xkb', '([^']+)'\)`)

// distribucionTeclado: la distribución de teclado de la PC con su nombre de XKB («latam»,
// «es», «us»…), para que la app traduzca lo que se escribe con el teclado del celu. Primero
// la del escritorio (KDE o GNOME) y si no, la del sistema; "" si no se sabe.
func distribucionTeclado() string {
	config := os.Getenv("XDG_CONFIG_HOME")
	if config == "" {
		casa, _ := os.UserHomeDir()
		config = filepath.Join(casa, ".config")
	}
	// KDE la guarda solo si se cambió en sus ajustes: Use=true y LayoutList=latam,us
	if datos, err := os.ReadFile(filepath.Join(config, "kxkbrc")); err == nil {
		valores := map[string]string{}
		for _, linea := range strings.Split(string(datos), "\n") {
			if clave, valor, ok := strings.Cut(strings.TrimSpace(linea), "="); ok {
				valores[clave] = valor
			}
		}
		if valores["Use"] == "true" && valores["LayoutList"] != "" {
			return primeraDistribucion(valores["LayoutList"])
		}
	}
	if strings.Contains(os.Getenv("XDG_CURRENT_DESKTOP"), "GNOME") {
		// [('xkb', 'latam'), ('xkb', 'us')]
		_, salida := correr(5*time.Second, "gsettings", "get", "org.gnome.desktop.input-sources", "sources")
		if m := reFuenteGnome.FindStringSubmatch(salida); m != nil {
			return primeraDistribucion(m[1])
		}
	}
	_, salida := correr(5*time.Second, "localectl", "status")
	for _, linea := range strings.Split(salida, "\n") {
		if valor, ok := strings.CutPrefix(strings.TrimSpace(linea), "X11 Layout:"); ok {
			return primeraDistribucion(valor)
		}
	}
	return ""
}

// primeraDistribucion: «latam+deadtilde,us» → «latam».
func primeraDistribucion(lista string) string {
	primera, _, _ := strings.Cut(strings.TrimSpace(lista), ",")
	primera, _, _ = strings.Cut(primera, "+")
	return strings.TrimSpace(primera)
}

// ---------------------------------------------------------------------- WoW
// Battle.net con Faugus (flatpak) y Proton: los procesos se reconocen por su línea de
// comando, que lleva el .exe de Windows.

var (
	patronWow       = regexp.MustCompile(`Wow\.exe`)
	patronBattlenet = regexp.MustCompile(`Battle\.net\.exe`)
	cmdBattlenet    = []string{"flatpak", "run", "--command=/app/bin/faugus-launcher",
		"io.github.Faugus.faugus-launcher", "--game", "battlenet"}
)

func wowInstalado() bool {
	casa, _ := os.UserHomeDir()
	faugus := false
	for _, dir := range []string{"/var/lib/flatpak/app", filepath.Join(casa, ".local/share/flatpak/app")} {
		if _, err := os.Stat(filepath.Join(dir, "io.github.Faugus.faugus-launcher")); err == nil {
			faugus = true
		}
	}
	_, err := os.Stat(filepath.Join(casa, "Faugus", "battlenet")) // el prefijo de Battle.net
	return faugus && err == nil
}

// procesos: los que tienen el patrón en su línea de comando (como pgrep -f).
func procesos(patron *regexp.Regexp) []int {
	entradas, _ := os.ReadDir("/proc")
	propio := os.Getpid()
	pids := []int{}
	for _, entrada := range entradas {
		pid, err := strconv.Atoi(entrada.Name())
		if err != nil || pid == propio {
			continue
		}
		crudo, err := os.ReadFile(filepath.Join("/proc", entrada.Name(), "cmdline"))
		if err == nil && patron.Match(crudo) {
			pids = append(pids, pid)
		}
	}
	return pids
}

func wowAbierto() bool       { return len(procesos(patronWow)) > 0 }
func battlenetAbierto() bool { return len(procesos(patronBattlenet)) > 0 }

func terminarWow(forzar bool) {
	senal := syscall.SIGTERM
	if forzar {
		senal = syscall.SIGKILL
	}
	for _, pid := range procesos(patronWow) {
		syscall.Kill(pid, senal)
	}
}

func abrirBattlenet() error {
	// Unidad propia: si el host se reinicia, Battle.net sigue vivo.
	args := append([]string{"--user", "--collect", "--quiet",
		"--unit", "cloudgaming-battlenet-" + strconv.FormatInt(time.Now().Unix(), 10), "--"}, cmdBattlenet...)
	cmd := exec.Command("systemd-run", args...)
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}

// -------------------------------------------------------------------- juegos
// Los instalados en la PC, para agregarlos a «Jugar» (ver juegos.go).

const puedeCerrarJuegos = true

func juegosDelSistema() []juegoInstalado {
	casa, _ := os.UserHomeDir()
	juegos := []juegoInstalado{}
	// Steam: el del sistema o, si no, el de Flathub. Se abre por su dirección
	// steam://rungameid/<número>: Steam lanza el juego solo, sin Big Picture.
	if raiz := filepath.Join(casa, ".local/share/Steam"); existe(filepath.Join(raiz, "steamapps")) {
		juegos = append(juegos, juegosSteam(raiz, func(id string) string { return "setsid steam steam://rungameid/" + id })...)
	} else if raiz := filepath.Join(casa, ".var/app/com.valvesoftware.Steam/.local/share/Steam"); existe(raiz) {
		juegos = append(juegos, juegosSteam(raiz, func(id string) string {
			return "flatpak run com.valvesoftware.Steam steam://rungameid/" + id
		})...)
	}
	juegos = append(juegos, juegosLutris(casa)...)
	return append(juegos, juegosFaugus(casa)...)
}

// Lutris guarda su biblioteca en SQLite: se lee con el Python del sistema (Lutris lo
// necesita, así que está) y sin tocarla. Su línea de comando no sirve con Lutris abierto:
// le pasa el pedido a la ventana abierta.
const scriptLutris = `
import json, sqlite3, sys, urllib.parse
base = sqlite3.connect('file:' + urllib.parse.quote(sys.argv[1]) + '?mode=ro', uri=True)
filas = base.execute('select id, name, runner, directory from games where installed = 1')
print(json.dumps([dict(zip(('id', 'name', 'runner', 'directory'), f)) for f in filas]))
`

func juegosLutris(casa string) []juegoInstalado {
	base, lanzador := filepath.Join(casa, ".local/share/lutris/pga.db"), "lutris"
	if ruta, err := exec.LookPath("lutris"); err == nil && existe(base) {
		lanzador = ruta
	} else if base = filepath.Join(casa, ".var/app/net.lutris.Lutris/data/lutris/pga.db"); existe(base) {
		lanzador = "flatpak run net.lutris.Lutris"
	} else {
		return nil
	}
	codigo, salida := correr(15*time.Second, "python3", "-I", "-c", scriptLutris, base)
	var filas []struct {
		ID        int
		Name      string
		Runner    string
		Directory string
	}
	if codigo != 0 || json.Unmarshal([]byte(salida), &filas) != nil {
		log.Printf("juegos: no pude leer la biblioteca de Lutris (%d)", codigo)
		return nil
	}
	juegos := []juegoInstalado{}
	for _, f := range filas {
		id := strconv.Itoa(f.ID)
		juego := juegoInstalado{
			ID: "lutris:" + id, Nombre: f.Name, Origen: "Lutris",
			cmd: lanzador + " lutris:rungameid/" + id, firma: "lutris:rungameid/" + id,
		}
		// En los de Wine la carpeta del juego es su prefijo (ahí vive todo lo que abre).
		if f.Runner == "wine" && f.Directory != "" {
			juego.cerrar = "prefijo:" + f.Directory
		}
		juegos = append(juegos, juego)
	}
	return juegos
}

func juegosFaugus(casa string) []juegoInstalado {
	archivo, lanzador := filepath.Join(casa, ".local/share/faugus-launcher/games.json"), "faugus-launcher"
	if _, err := exec.LookPath("faugus-launcher"); err != nil || !existe(archivo) {
		archivo = filepath.Join(casa, ".var/app/io.github.Faugus.faugus-launcher/data/faugus-launcher/games.json")
		lanzador = "flatpak run --command=/app/bin/faugus-launcher io.github.Faugus.faugus-launcher"
	}
	var lista []struct {
		GameID string
		Title  string
		Prefix string
		Hidden bool
	}
	if !leerJSON(archivo, &lista) {
		return nil
	}
	juegos := []juegoInstalado{}
	for _, j := range lista {
		if j.GameID == "" || j.Title == "" || j.Hidden {
			continue
		}
		juego := juegoInstalado{
			ID: "faugus:" + j.GameID, Nombre: j.Title, Origen: "Faugus",
			cmd: lanzador + " --game " + j.GameID, firma: "--game " + j.GameID,
		}
		if j.Prefix != "" {
			juego.cerrar = "prefijo:" + j.Prefix
		}
		juegos = append(juegos, juego)
	}
	return juegos
}

// scriptsMonitorVirtual: los de la PC del dueño (scripts/ del proyecto, enlazados en
// ~/.local/bin), que ponen la pantalla del tamaño del celu durante el stream.
func scriptsMonitorVirtual() (string, string) {
	casa, _ := os.UserHomeDir()
	inicio := filepath.Join(casa, ".local/bin/cloudgaming-vmon-start")
	fin := filepath.Join(casa, ".local/bin/cloudgaming-vmon-stop")
	if existe(inicio) && existe(fin) {
		return inicio, fin
	}
	return "", ""
}

// procesosDelJuego: los procesos de un juego, «steam:<número>» (Steam les pone SteamAppId
// a sus procesos, también a los de Proton) o «prefijo:<carpeta>» (Wine: WINEPREFIX, o
// STEAM_COMPAT_DATA_PATH con Proton/umu). Se reconocen por su entorno, que se puede leer
// aunque corran en un flatpak.
func procesosDelJuego(cual string) []int {
	tipo, valor, _ := strings.Cut(cual, ":")
	if valor == "" {
		return nil
	}
	var delJuego func(variable string) bool
	switch tipo {
	case "steam":
		delJuego = func(v string) bool {
			return v == "SteamAppId="+valor || v == "SteamGameId="+valor || v == "STEAM_COMPAT_APP_ID="+valor
		}
	case "prefijo":
		prefijo := rutaReal(valor)
		delJuego = func(v string) bool {
			nombre, ruta, _ := strings.Cut(v, "=")
			if nombre != "WINEPREFIX" && nombre != "STEAM_COMPAT_DATA_PATH" {
				return false
			}
			ruta = strings.TrimSuffix(strings.TrimSuffix(ruta, "/"), "/pfx")
			return ruta != "" && rutaReal(ruta) == prefijo
		}
	default:
		return nil
	}
	pids := []int{}
	entradas, _ := os.ReadDir("/proc")
	for _, entrada := range entradas {
		pid, err := strconv.Atoi(entrada.Name())
		if err != nil || pid == os.Getpid() {
			continue
		}
		entorno, err := os.ReadFile(filepath.Join("/proc", entrada.Name(), "environ"))
		if err != nil {
			continue // de otro usuario, o ya terminó
		}
		for _, variable := range strings.Split(string(entorno), "\x00") {
			if delJuego(variable) {
				pids = append(pids, pid)
				break
			}
		}
	}
	return pids
}

// cerrarJuego cierra todo lo de un juego (ver procesosDelJuego): primero les pide que
// terminen y a los 10 s los cierra a la fuerza. Lo corre Sunshine antes y después del
// stream (-cerrar-juego).
func cerrarJuego(cual string) {
	pids := procesosDelJuego(cual)
	if len(pids) == 0 {
		return
	}
	log.Printf("cerrando %s: %d procesos", cual, len(pids))
	for _, pid := range pids {
		syscall.Kill(pid, syscall.SIGTERM)
	}
	for range 20 {
		time.Sleep(500 * time.Millisecond)
		if pids = procesosDelJuego(cual); len(pids) == 0 {
			return
		}
	}
	for _, pid := range pids {
		syscall.Kill(pid, syscall.SIGKILL)
	}
}

var (
	reVentana    = regexp.MustCompile(`0x[0-9a-fA-F]+`)
	rePidVentana = regexp.MustCompile(`_NET_WM_PID\(CARDINAL\) = (\d+)`)
)

// ventanaDelJuego: el juego ya tiene una ventana en la pantalla. Se pregunta al servidor
// X (los juegos de Wine y Proton van por XWayland): Proton les pone la clase
// «steam_app_<número>»; si no, sirve que la ventana sea de uno de sus procesos (no anda
// con los de un flatpak, que tienen otra numeración: ahí queda solo «abierto»).
func ventanaDelJuego(cual string, pids []int) bool {
	codigo, salida := correr(3*time.Second, "xprop", "-root", "_NET_CLIENT_LIST")
	if codigo != 0 {
		return false
	}
	clase := ""
	if tipo, valor, _ := strings.Cut(cual, ":"); tipo == "steam" {
		clase = `"steam_app_` + valor + `"`
	}
	delJuego := map[int]bool{}
	for _, pid := range pids {
		delJuego[pid] = true
	}
	// «_NET_CLIENT_LIST(WINDOW): window id # 0x2400043, 0x…»
	for _, ventana := range reVentana.FindAllString(salida, -1) {
		_, datos := correr(2*time.Second, "xprop", "-id", ventana, "_NET_WM_PID", "WM_CLASS")
		if clase != "" && strings.Contains(datos, clase) {
			return true
		}
		if m := rePidVentana.FindStringSubmatch(datos); m != nil {
			if pid, _ := strconv.Atoi(m[1]); delJuego[pid] {
				return true
			}
		}
	}
	return false
}

// juegoBattlenet: Battle.net (y WoW) con Faugus, para reconocer la app «WoW Forever».
func juegoBattlenet() string {
	casa, _ := os.UserHomeDir()
	return "prefijo:" + filepath.Join(casa, "Faugus", "battlenet")
}

// rutaReal: con los enlaces resueltos (en Bazzite /home es un enlace a /var/home).
func rutaReal(ruta string) string {
	if real, err := filepath.EvalSymlinks(ruta); err == nil {
		return real
	}
	return filepath.Clean(ruta)
}
