//go:build windows

package main

// Jugar desde el navegador: moonlight-web-stream (un cliente de Moonlight que pasa el
// stream al navegador por WebRTC) al lado de Sunshine. Solo escucha en 127.0.0.1: se entra
// por el host (/navegador/), que le dice quién es, lo empareja con Sunshine solo y lo abre
// sin ventana (es un programa de consola; ver navegador.go del host). Sus datos van en la
// carpeta de la persona: corre sin permisos de administrador y no puede escribir en
// Archivos de programa. Y la dirección segura (HTTPS) de Tailscale para el menú: sin ella
// el navegador no deja usar el joystick.

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	navegadorVersion = "3.0.2"
	navegadorURL     = "https://github.com/MrCreativ3001/moonlight-web-stream/releases/download/v3.0.2/moonlight-web-x86_64-pc-windows-gnu.zip"
	navegadorSHA256  = "50ffc03ceb96561fefb000c51c98c4080fd292599e4d6b017187083472b0ac6d"
	// La tarea que lo abría en una versión de prueba (dejaba una ventana de consola a la vista).
	tareaNavegadorVieja = "CloudGaming Navegador"
	reglaNavegador      = "CloudGaming Navegador"
	puertoNavegador     = 47779
	// Por donde va el video (WebRTC). La regla del cortafuegos solo los abre para la red de
	// Tailscale.
	puertosWebRTC = "40000-40100"
	redTailscale  = "100.64.0.0/10"
)

var dirNavegador = filepath.Join(destino, "navegador")

var exeNavegador = filepath.Join(dirNavegador, "web-server.exe")

// argumentosHost: el host atiende el navegador en /navegador/ y lo mantiene abierto.
func argumentosHost() string {
	return fmt.Sprintf(`-navegador http://127.0.0.1:%d -navegador-programa "%s"`, puertoNavegador, exeNavegador)
}

// pasoNavegador deja sus archivos, su configuración y el cortafuegos. Lo abre el host
// (pasoHost, que viene después, revisa que ande).
func pasoNavegador() {
	titulo("3. Jugar desde el navegador (moonlight-web-stream)")
	exe := exeNavegador
	version, _ := os.ReadFile(filepath.Join(dirNavegador, "version.txt"))
	alDia := strings.TrimSpace(string(version)) == navegadorVersion && existe(exe)
	config := configNavegador()
	actual, _ := os.ReadFile(filepath.Join(dirNavegador, "server", "config.json"))
	configAlDia := bytes.Equal(actual, config)
	vieja := tareaExisteNombre(tareaNavegadorVieja)
	if alDia && configAlDia && !vieja && reglaDelPrograma(reglaNavegador, exe) {
		ok("el stream para el navegador está instalado")
		return
	}
	switch {
	case !alDia:
		falta("falta el stream para el navegador (o es otra versión)")
	case !configAlDia || vieja:
		falta("el stream para el navegador hay que acomodarlo")
	default:
		falta("el cortafuegos no deja pasar el video al navegador")
	}
	if revisando() {
		return
	}

	// El host lo vuelve a abrir si se cierra: primero el host (pasoHost lo abre de nuevo).
	cerrarHost()
	cerrarNavegador(exe)
	if vieja {
		correr("schtasks", "/Delete", "/TN", tareaNavegadorVieja, "/F")
	}
	if !alDia {
		dice("Lo bajo (moonlight-web-stream " + navegadorVersion + ", libre, de GitHub)…")
		zipBajado := bajar(navegadorURL, "moonlight-web.zip")
		if huella := sha256De(zipBajado); huella != navegadorSHA256 {
			errorFatal("el stream para el navegador que bajé no es el esperado (huella " + huella + ")")
		}
		if err := descomprimir(zipBajado, "package/", dirNavegador); err != nil {
			errorFatal("no pude descomprimir el stream para el navegador: " + err.Error())
		}
	}
	// La configuración es nuestra; sus datos (con el emparejamiento) quedan en la carpeta de
	// la persona y se conservan.
	if err := os.MkdirAll(filepath.Join(dirNavegador, "server"), 0o755); err == nil {
		err = os.WriteFile(filepath.Join(dirNavegador, "server", "config.json"), config, 0o644)
	}
	if err := os.MkdirAll(filepath.Join(datos, "navegador"), 0o755); err != nil {
		errorFatal("no pude crear la carpeta de datos del navegador: " + err.Error())
	}
	os.WriteFile(filepath.Join(dirNavegador, "version.txt"), []byte(navegadorVersion+"\n"), 0o644)

	correr("netsh", "advfirewall", "firewall", "delete", "rule", "name="+reglaNavegador)
	if codigo, salida := correr("netsh", "advfirewall", "firewall", "add", "rule", "name="+reglaNavegador,
		"dir=in", "action=allow", "protocol=UDP", "localport="+puertosWebRTC, "remoteip="+redTailscale,
		"program="+exe, "profile=any", "enable=yes"); codigo != 0 {
		errorFatal("no pude agregar la regla del cortafuegos del navegador: " + strings.TrimSpace(salida))
	}
	ok("el stream para el navegador está instalado (lo abre y lo empareja el host)")
}

func configNavegador() []byte {
	config := map[string]any{
		"data_storage": map[string]any{"type": "json", "path": filepath.Join(datos, "navegador", "data.json"),
			"session_expiration_check_interval": map[string]int{"secs": 300, "nanos": 0}},
		"webrtc": map[string]any{
			"ice_servers": []map[string]any{{"urls": []string{"stun:stun.l.google.com:19302", "stun:stun1.l.google.com:3478"},
				"username": "", "credential": ""}},
			"ice_server_script": nil, "port_range": map[string]int{"min": 40000, "max": 40100},
			"nat_1to1": nil, "include_loopback_candidates": true,
		},
		"web_server": map[string]any{
			"bind_address": fmt.Sprintf("127.0.0.1:%d", puertoNavegador), "certificate": nil,
			"url_path_prefix": "/navegador", "session_cookie_secure": true,
			"session_cookie_expiration":       map[string]int{"secs": 86400, "nanos": 0},
			"first_login_create_admin":        true,
			"first_login_assign_global_hosts": true,
			// El host le pasa quién entra en este encabezado (y no deja que lo mande otro).
			"forwarded_header": map[string]any{"username_header": "X-Cloudgaming-Usuario",
				"auto_create_missing_user": true, "ignore_case": false},
		},
		// Sin espacios: moonlight-web lo pone en una dirección y falla con ellos.
		"moonlight": map[string]any{"default_http_port": 47989, "pair_device_name": "CloudGaming-Web"},
		"log":       map[string]any{"level_filter": "INFO", "file_path": nil, "dev_venator": false},
	}
	crudo, _ := json.MarshalIndent(config, "", "  ")
	return crudo
}

// descomprimir saca del zip lo que está en «dentro» (su carpeta raíz) a «hacia».
func descomprimir(archivo, dentro, hacia string) error {
	zipLeido, err := zip.OpenReader(archivo)
	if err != nil {
		return err
	}
	defer zipLeido.Close()
	base, _ := filepath.Abs(hacia)
	for _, f := range zipLeido.File {
		nombre := strings.TrimPrefix(f.Name, dentro)
		if nombre == f.Name || nombre == "" {
			continue
		}
		ruta := filepath.Join(base, filepath.FromSlash(nombre))
		if !strings.HasPrefix(ruta, base+string(filepath.Separator)) {
			return fmt.Errorf("ruta inválida en el zip: %s", f.Name)
		}
		if f.FileInfo().IsDir() {
			os.MkdirAll(ruta, 0o755)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(ruta), 0o755); err != nil {
			return err
		}
		origen, err := f.Open()
		if err != nil {
			return err
		}
		copia, err := os.Create(ruta)
		if err == nil {
			_, err = io.Copy(copia, origen)
			if errCerrar := copia.Close(); err == nil {
				err = errCerrar
			}
		}
		origen.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

// navegadorResponde: contesta su API (sin usuario dice 401: igual está andando).
func navegadorResponde(espera time.Duration) bool {
	cliente := &http.Client{Timeout: 2 * time.Second}
	limite := time.Now().Add(espera)
	for {
		respuesta, err := cliente.Get(fmt.Sprintf("http://127.0.0.1:%d/navegador/api/hosts", puertoNavegador))
		if err == nil {
			respuesta.Body.Close()
			return true
		}
		if time.Now().After(limite) {
			return false
		}
		time.Sleep(500 * time.Millisecond)
	}
}

// cerrarNavegador: su tarea, y el programa si sigue abierto (solo el nuestro: el nombre
// web-server.exe es muy común).
func cerrarNavegador(exe string) {
	correr("schtasks", "/End", "/TN", tareaNavegadorVieja)
	ruta := strings.ReplaceAll(exe, "'", "''")
	correr("powershell.exe", "-NoProfile", "-NonInteractive", "-Command",
		"Get-Process web-server -ErrorAction SilentlyContinue | Where-Object { $_.Path -eq '"+ruta+"' } | Stop-Process -Force")
	time.Sleep(time.Second) // que Windows suelte los archivos
}

func tareaExisteNombre(nombre string) bool {
	codigo, _ := correr("schtasks", "/Query", "/TN", nombre)
	return codigo == 0
}

func reglaDelPrograma(nombre, exe string) bool {
	codigo, salida := correr("netsh", "advfirewall", "firewall", "show", "rule", "name="+nombre, "verbose")
	return codigo == 0 && strings.Contains(strings.ToLower(salida), strings.ToLower(exe))
}

// ------------------------------------------------------------------ HTTPS

// pasoHTTPS: el menú también en https://<esta-pc>.<tu-red>.ts.net (tailscale serve). La app
// no lo necesita; el navegador sí, para dejar usar el joystick. Si la red de Tailscale
// todavía no tiene HTTPS, Tailscale da un enlace para activarlo: se abre y no se espera.
func pasoHTTPS() {
	titulo("5. Dirección segura para el navegador (HTTPS de Tailscale)")
	ts := programaTailscale()
	if codigo, salida := correr(ts, "serve", "status", "--json"); codigo == 0 &&
		strings.Contains(salida, fmt.Sprintf("127.0.0.1:%d", puerto)) {
		ok("el menú tiene dirección segura: " + direccionSegura(ts))
		return
	}
	falta("el menú no tiene dirección segura (sin ella, en el navegador no anda el joystick)")
	if revisando() {
		return
	}
	if sinLogin {
		dice("(prueba: sin sesión de Tailscale no se puede)")
		return
	}
	// «serve» espera si hay que activar HTTPS en la red: se le da un rato y se sigue.
	ctx, cancelar := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancelar()
	cmd := exec.CommandContext(ctx, ts, "serve", "--bg", "--yes", fmt.Sprintf("http://127.0.0.1:%d", puerto))
	crudo, err := cmd.CombinedOutput()
	salida := desdeOEM(crudo)
	codigo := 0
	if err != nil {
		codigo = -1
	}
	anotarComando(ts, cmd.Args[1:], codigo, salida)
	if err == nil {
		ok("el menú tiene dirección segura: " + direccionSegura(ts))
		return
	}
	if enlace := reEnlace.FindString(salida); strings.Contains(enlace, "tailscale.com") {
		dice("Tu red de Tailscale todavía no tiene HTTPS. Se abre una página para activarlo:")
		dice("aceptala y después volvé a abrir este instalador (lo demás ya queda listo).")
		dice("  " + enlace)
		abrirEnNavegador(enlace)
		return
	}
	dice("No pude activar la dirección segura; desde el navegador se puede jugar igual, pero sin joystick.")
}

// direccionSegura: https://<nombre de la PC en Tailscale>/
func direccionSegura(ts string) string {
	_, salida := correr(ts, "status", "--json", "--peers=false")
	var estado struct {
		Self struct{ DNSName string }
	}
	if json.Unmarshal([]byte(salida), &estado) != nil || estado.Self.DNSName == "" {
		return "https://<esta PC>.<tu red>.ts.net/"
	}
	return "https://" + strings.TrimSuffix(estado.Self.DNSName, ".") + "/"
}
