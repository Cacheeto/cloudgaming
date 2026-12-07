package main

import (
	"io"
	"log"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

// En Windows todo lo del host va en %APPDATA%\CloudGaming.
func lugaresDelSistema() lugares {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = os.TempDir()
	}
	dir = filepath.Join(dir, "CloudGaming")
	return lugares{config: dir, estado: dir}
}

// prepararRegistro: el host corre sin ventana, así que los mensajes van a host.log
// (se empieza de nuevo cuando pasa de 1 MB).
func prepararRegistro() {
	ruta := filepath.Join(lugar.estado, "host.log")
	modo := os.O_CREATE | os.O_WRONLY | os.O_APPEND
	if info, err := os.Stat(ruta); err == nil && info.Size() > 1<<20 {
		modo |= os.O_TRUNC
	}
	archivo, err := os.OpenFile(ruta, modo, 0o600)
	if err != nil {
		return
	}
	// El archivo primero: abierto sin consola (por la tarea programada) la salida de errores
	// falla, y MultiWriter deja de escribir en el primero que falla.
	log.SetOutput(io.MultiWriter(archivo, os.Stderr))
	log.SetFlags(log.Ldate | log.Ltime)
}

const sinVentana = 0x08000000 // CREATE_NO_WINDOW

// ocultarVentana: que los programas de consola (tailscale, nvidia-smi, tasklist) no abran
// una ventana negra cada vez que el host los usa.
func ocultarVentana(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: sinVentana}
}

func programaTailscale() string {
	if ruta, err := exec.LookPath("tailscale"); err == nil {
		return ruta
	}
	return filepath.Join(carpetaProgramas(), "Tailscale", "tailscale.exe")
}

func carpetaProgramas() string {
	if dir := os.Getenv("ProgramFiles"); dir != "" {
		return dir
	}
	return `C:\Program Files`
}

func dirSunshine() string {
	return filepath.Join(carpetaProgramas(), "Sunshine", "config")
}

// ----------------------------------------------------------------------- PC

var (
	kernel32           = syscall.NewLazyDLL("kernel32.dll")
	procGetSystemTimes = kernel32.NewProc("GetSystemTimes")
	procMemoryStatusEx = kernel32.NewProc("GlobalMemoryStatusEx")
	procGetTickCount64 = kernel32.NewProc("GetTickCount64")
)

var (
	user32                    = syscall.NewLazyDLL("user32.dll")
	procGetKeyboardLayoutName = user32.NewProc("GetKeyboardLayoutNameW")
)

// distribucionTeclado: la distribución de teclado de Windows con el nombre que le da Linux
// («latam», «es», «us»), para que la app traduzca lo que se escribe con el teclado del celu.
// Con otra: «windows-<código>», y la app manda el texto tal cual (Windows lo escribe bien con
// cualquier distribución).
func distribucionTeclado() string {
	var nombre [9]uint16 // KL_NAMELENGTH
	if r, _, _ := procGetKeyboardLayoutName.Call(uintptr(unsafe.Pointer(&nombre[0]))); r == 0 {
		return ""
	}
	codigo := strings.ToUpper(syscall.UTF16ToString(nombre[:]))
	switch valor, err := strconv.ParseUint(codigo, 16, 32); {
	case err != nil:
	case codigo == "00000409":
		return "us"
	case codigo == "0000040A" || codigo == "00000C0A": // España
		return "es"
	case valor>>16 == 0 && valor&0x3FF == 0x0A: // las demás de español: la latinoamericana
		return "latam"
	}
	return "windows-" + codigo
}

func tiemposCPU() (inactivo, total uint64, ok bool) {
	var ocioso, nucleo, usuario syscall.Filetime
	r, _, _ := procGetSystemTimes.Call(uintptr(unsafe.Pointer(&ocioso)),
		uintptr(unsafe.Pointer(&nucleo)), uintptr(unsafe.Pointer(&usuario)))
	if r == 0 {
		return 0, 0, false
	}
	valor := func(f syscall.Filetime) uint64 { return uint64(f.HighDateTime)<<32 | uint64(f.LowDateTime) }
	// El tiempo del núcleo ya incluye el ocioso.
	return valor(ocioso), valor(nucleo) + valor(usuario), true
}

type estadoMemoria struct {
	largo, carga                                   uint32
	total, disponible                              uint64
	paginacionTotal, paginacionLibre, virtualTotal uint64
	virtualLibre, virtualExtendidaLibre            uint64
}

func memoria() (total, disponible int64) {
	m := estadoMemoria{}
	m.largo = uint32(unsafe.Sizeof(m))
	if r, _, _ := procMemoryStatusEx.Call(uintptr(unsafe.Pointer(&m))); r == 0 {
		return 0, 0
	}
	return int64(m.total), int64(m.disponible)
}

func encendida() (float64, bool) {
	ms, _, _ := procGetTickCount64.Call()
	return float64(ms) / 1000, true
}

// notificar: un aviso de Windows (sale en la pantalla de la PC, que es la que se ve en el
// stream). El texto va por variables de entorno: nunca se mete adentro del script.
const scriptAviso = `
[Windows.UI.Notifications.ToastNotificationManager, Windows.UI.Notifications, ContentType = WindowsRuntime] | Out-Null
$xml = [Windows.UI.Notifications.ToastNotificationManager]::GetTemplateContent([Windows.UI.Notifications.ToastTemplateType]::ToastText02)
$t = $xml.GetElementsByTagName('text')
$t.Item(0).AppendChild($xml.CreateTextNode($env:CLOUDGAMING_TITULO)) | Out-Null
$t.Item(1).AppendChild($xml.CreateTextNode($env:CLOUDGAMING_TEXTO)) | Out-Null
$app = '{1AC14E77-02E7-4E5D-B744-2EB1AE5198B7}\WindowsPowerShell\v1.0\powershell.exe'
[Windows.UI.Notifications.ToastNotificationManager]::CreateToastNotifier($app).Show([Windows.UI.Notifications.ToastNotification]::new($xml))
`

func notificar(titulo, texto string, urgente bool) {
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", scriptAviso)
	cmd.Env = append(os.Environ(), "CLOUDGAMING_TITULO="+titulo, "CLOUDGAMING_TEXTO="+texto)
	ocultarVentana(cmd)
	if cmd.Start() == nil {
		go cmd.Wait()
	}
}

// reiniciarSunshine: en Windows Sunshine corre como servicio, que lo vuelve a abrir
// solo cuando se reinicia desde su API (como el botón de su página).
func reiniciarSunshine() {
	sunshine.pedir("POST", "/api/restart", nil)
}

// ---------------------------------------------------------------------- WoW

func lanzadorBattlenet() string {
	dir := os.Getenv("ProgramFiles(x86)")
	if dir == "" {
		dir = `C:\Program Files (x86)`
	}
	return filepath.Join(dir, "Battle.net", "Battle.net Launcher.exe")
}

func wowInstalado() bool {
	_, err := os.Stat(lanzadorBattlenet())
	return err == nil
}

func procesoAbierto(imagen string) bool {
	_, salida := correr(5*time.Second, "tasklist", "/FI", "IMAGENAME eq "+imagen, "/FO", "CSV", "/NH")
	return strings.Contains(strings.ToLower(salida), `"`+strings.ToLower(imagen)+`"`)
}

func wowAbierto() bool       { return procesoAbierto("Wow.exe") }
func battlenetAbierto() bool { return procesoAbierto("Battle.net.exe") }

func terminarWow(forzar bool) {
	args := []string{"/IM", "Wow.exe"}
	if forzar {
		args = append(args, "/F")
	}
	correr(10*time.Second, "taskkill", args...)
}

func abrirBattlenet() error {
	cmd := exec.Command(lanzadorBattlenet())
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}

// -------------------------------------------------------------------- juegos
// Los instalados en la PC, para agregarlos a «Jugar» (ver juegos.go). En Windows Sunshine
// abre las direcciones (steam://, com.epicgames.launcher://) como el Explorador.
// Los juegos se reconocen por la carpeta donde están instalados («carpeta:<ruta>»): sus
// procesos son los que corren un programa de ahí adentro.

const puedeCerrarJuegos = true

func juegoBattlenet() string { return "" }

var (
	procQueryFullProcessImageName = kernel32.NewProc("QueryFullProcessImageNameW")
	procEnumWindows               = user32.NewProc("EnumWindows")
	procGetWindowThreadProcessId  = user32.NewProc("GetWindowThreadProcessId")
	procIsWindowVisible           = user32.NewProc("IsWindowVisible")
)

// rutaDelProceso: el programa que corre ese proceso ("" si no se puede ver).
func rutaDelProceso(pid uint32) string {
	const consultaLimitada = 0x1000 // PROCESS_QUERY_LIMITED_INFORMATION
	proceso, err := syscall.OpenProcess(consultaLimitada, false, pid)
	if err != nil {
		return ""
	}
	defer syscall.CloseHandle(proceso)
	ruta := make([]uint16, 1024)
	largo := uint32(len(ruta))
	if r, _, _ := procQueryFullProcessImageName.Call(uintptr(proceso), 0,
		uintptr(unsafe.Pointer(&ruta[0])), uintptr(unsafe.Pointer(&largo))); r == 0 {
		return ""
	}
	return syscall.UTF16ToString(ruta[:largo])
}

// procesosDelJuego: los que corren un programa de la carpeta del juego. Se le pregunta
// directo a Windows (con PowerShell tardaba segundos, y la app pregunta cada uno).
func procesosDelJuego(cual string) []int {
	tipo, carpeta, _ := strings.Cut(cual, ":")
	if tipo != "carpeta" || carpeta == "" {
		return nil
	}
	prefijo := strings.ToLower(strings.TrimRight(filepath.Clean(carpeta), `\`) + `\`)
	foto, err := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil
	}
	defer syscall.CloseHandle(foto)
	var proceso syscall.ProcessEntry32
	proceso.Size = uint32(unsafe.Sizeof(proceso))
	pids := []int{}
	for err = syscall.Process32First(foto, &proceso); err == nil; err = syscall.Process32Next(foto, &proceso) {
		if int(proceso.ProcessID) == os.Getpid() {
			continue
		}
		if ruta := rutaDelProceso(proceso.ProcessID); strings.HasPrefix(strings.ToLower(ruta), prefijo) {
			pids = append(pids, int(proceso.ProcessID))
		}
	}
	return pids
}

// Para recorrer las ventanas: Windows llama a una función por cada una. Se arma una sola
// vez (Go tiene un límite de estas funciones y no las libera) y se usa de a una consulta.
var (
	ventanasMu     sync.Mutex
	ventanasPids   map[uint32]bool
	ventanaVisible bool
	porVentana     = syscall.NewCallback(func(ventana uintptr, _ uintptr) uintptr {
		var pid uint32
		procGetWindowThreadProcessId.Call(ventana, uintptr(unsafe.Pointer(&pid)))
		if ventanasPids[pid] {
			if visible, _, _ := procIsWindowVisible.Call(ventana); visible != 0 {
				ventanaVisible = true
				return 0 // listo, no hace falta seguir
			}
		}
		return 1
	})
)

// ventanaDelJuego: alguno de sus procesos tiene una ventana a la vista (el host corre en
// la sesión de la persona, así que ve su escritorio).
func ventanaDelJuego(_ string, pids []int) bool {
	if len(pids) == 0 {
		return false
	}
	ventanasMu.Lock()
	defer ventanasMu.Unlock()
	ventanasPids = map[uint32]bool{}
	for _, pid := range pids {
		ventanasPids[uint32(pid)] = true
	}
	ventanaVisible = false
	procEnumWindows.Call(porVentana, 0)
	return ventanaVisible
}

// cerrarJuego: primero les pide que se cierren (como la X de la ventana) y a los 10 s
// los cierra a la fuerza.
func cerrarJuego(cual string) {
	pids := procesosDelJuego(cual)
	if len(pids) == 0 {
		return
	}
	log.Printf("cerrando %s: %d procesos", cual, len(pids))
	args := []string{}
	for _, pid := range pids {
		args = append(args, "/PID", strconv.Itoa(pid))
	}
	correr(10*time.Second, "taskkill", args...)
	for limite := time.Now().Add(10 * time.Second); time.Now().Before(limite); {
		time.Sleep(500 * time.Millisecond)
		if pids = procesosDelJuego(cual); len(pids) == 0 {
			return
		}
	}
	args = []string{"/F", "/T"}
	for _, pid := range pids {
		args = append(args, "/PID", strconv.Itoa(pid))
	}
	correr(10*time.Second, "taskkill", args...)
}

func scriptsMonitorVirtual() (string, string) { return "", "" }

func juegosDelSistema() []juegoInstalado {
	juegos := []juegoInstalado{}
	if raiz := carpetaSteam(); raiz != "" {
		for _, juego := range juegosSteam(raiz, func(id string) string { return "steam://rungameid/" + id }) {
			juego.cerrar = ""
			if juego.carpeta != "" {
				juego.cerrar = "carpeta:" + juego.carpeta
			}
			juegos = append(juegos, juego)
		}
	}
	return append(juegos, juegosEpic()...)
}

// carpetaSteam: donde está instalado Steam (lo anota en el registro del usuario).
func carpetaSteam() string {
	codigo, salida := correr(5*time.Second, "reg", "query", `HKCU\Software\Valve\Steam`, "/v", "SteamPath")
	if codigo == 0 {
		for _, linea := range strings.Split(salida, "\n") {
			if _, ruta, ok := strings.Cut(linea, "REG_SZ"); ok {
				if ruta = filepath.Clean(strings.TrimSpace(ruta)); existe(filepath.Join(ruta, "steamapps")) {
					return ruta
				}
			}
		}
	}
	if ruta := filepath.Join(os.Getenv("ProgramFiles(x86)"), "Steam"); existe(filepath.Join(ruta, "steamapps")) {
		return ruta
	}
	return ""
}

// juegosEpic: los del Epic Games Launcher (un manifiesto .item por juego instalado).
func juegosEpic() []juegoInstalado {
	manifiestos, _ := filepath.Glob(filepath.Join(os.Getenv("ProgramData"), `Epic\EpicGamesLauncher\Data\Manifests\*.item`))
	juegos := []juegoInstalado{}
	for _, manifiesto := range manifiestos {
		var m struct {
			DisplayName          string
			AppName              string
			InstallLocation      string
			AppCategories        []string
			BIsIncompleteInstall bool `json:"bIsIncompleteInstall"`
		}
		if !leerJSON(manifiesto, &m) || m.AppName == "" || m.DisplayName == "" || m.BIsIncompleteInstall {
			continue
		}
		esJuego := false
		for _, categoria := range m.AppCategories {
			esJuego = esJuego || categoria == "games"
		}
		if !esJuego {
			continue
		}
		direccion := "com.epicgames.launcher://apps/" + url.PathEscape(m.AppName) + "?action=launch&silent=true"
		juego := juegoInstalado{
			ID: "epic:" + m.AppName, Nombre: m.DisplayName, Origen: "Epic Games",
			separado: direccion, firma: direccion,
		}
		if m.InstallLocation != "" {
			juego.carpeta = m.InstallLocation
			juego.cerrar = "carpeta:" + m.InstallLocation
		}
		juegos = append(juegos, juego)
	}
	return juegos
}
