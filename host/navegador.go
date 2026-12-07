package main

// Jugar desde el navegador.
//
// moonlight-web-stream (github.com/MrCreativ3001/moonlight-web-stream) es un cliente de
// Moonlight que corre al lado de Sunshine, solo en 127.0.0.1, y le pasa el stream al
// navegador por WebRTC. El host lo atiende en /navegador/, detrás del mismo control de
// entrada que el menú, y le dice quién entra con un encabezado (su «forwarded_header»):
// así no pide otro usuario y contraseña. Su propia página de inicio (la lista de PC y de
// juegos) no se usa: el menú abre directo su página del stream, a la que el host le suma
// navegador.css y navegador.js (de la página del menú) para que se vea como el menú y
// hable castellano.
//
// moonlight-web-stream tiene que estar configurado con
//   web_server.url_path_prefix = "/navegador"
//   web_server.forwarded_header.username_header = "X-Cloudgaming-Usuario"

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	prefijoNavegador    = "/navegador"
	encabezadoNavegador = "X-Cloudgaming-Usuario"
	paginaStream        = prefijoNavegador + "/stream.html"
	// Lo que se le suma a su página del stream (los archivos están en web/).
	estiloStream = `<link rel="stylesheet" href="/navegador.css"><script src="/navegador.js" defer></script>`
)

var (
	urlNavegador      = flag.String("navegador", "", "dirección de moonlight-web-stream (por ejemplo http://127.0.0.1:8080) para jugar desde el navegador; vacío = no")
	usuarioNavegador  = flag.String("navegador-usuario", "cloudgaming", "usuario de moonlight-web-stream con el que entra el navegador")
	programaNavegador = flag.String("navegador-programa", "", "abrir y mantener abierto este moonlight-web-stream (web-server), sin ventana; para Windows, donde no hay systemd")
)

type Navegador struct {
	proxy   *httputil.ReverseProxy
	destino *url.URL
}

// nuevoNavegador: nil si no se configuró.
func nuevoNavegador() *Navegador {
	if *urlNavegador == "" {
		return nil
	}
	destino, err := url.Parse(*urlNavegador)
	if err != nil || destino.Host == "" {
		log.Printf("navegador: dirección inválida %q", *urlNavegador)
		return nil
	}
	proxy := &httputil.ReverseProxy{
		Rewrite: func(p *httputil.ProxyRequest) {
			p.SetURL(destino)
			// Pisa lo que mande el navegador: este encabezado es la entrada.
			p.Out.Header.Set(encabezadoNavegador, *usuarioNavegador)
			// Su página del stream se modifica: que llegue sin comprimir.
			if p.In.URL.Path == paginaStream {
				p.Out.Header.Del("Accept-Encoding")
			}
			// La galleta del menú no es asunto suyo.
			p.Out.Header.Del("Cookie")
			for _, galleta := range p.In.Cookies() {
				if galleta.Name != "panel" {
					p.Out.AddCookie(galleta)
				}
			}
		},
		ModifyResponse: vestirStream,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			log.Printf("navegador: %v", err)
			errorJSON(w, 502, "navegador_apagado")
		},
	}
	navegador := &Navegador{proxy: proxy, destino: destino}
	if *programaNavegador != "" {
		go navegador.mantener(*programaNavegador)
	}
	go navegador.preparar()
	return navegador
}

// responde: moonlight-web está andando (sin usuario contesta 401: alcanza).
func (n *Navegador) responde() bool {
	cliente := &http.Client{Timeout: 3 * time.Second}
	respuesta, err := cliente.Get(n.destino.JoinPath(prefijoNavegador, "api", "hosts").String())
	if err != nil {
		return false
	}
	respuesta.Body.Close()
	return true
}

// mantener abre moonlight-web sin ventana (es un programa de consola) desde su carpeta,
// donde busca server/config.json, y lo vuelve a abrir si se cierra. Si ya hay uno andando
// (por ejemplo, de antes de reiniciar el host) no abre otro.
func (n *Navegador) mantener(programa string) {
	for {
		if n.responde() {
			time.Sleep(30 * time.Second)
			continue
		}
		cmd := exec.Command(programa, "run")
		cmd.Dir = filepath.Dir(programa)
		ocultarVentana(cmd)
		desde := time.Now()
		if err := cmd.Start(); err != nil {
			log.Printf("navegador: no pude abrir %s: %v", programa, err)
			time.Sleep(time.Minute)
			continue
		}
		cmd.Wait()
		log.Printf("navegador: moonlight-web se cerró (%v)", cmd.ProcessState)
		if time.Since(desde) < 30*time.Second {
			time.Sleep(time.Minute) // se cae enseguida: no insistir tan seguido
		} else {
			time.Sleep(3 * time.Second)
		}
	}
}

func esDelNavegador(ruta string) bool {
	return ruta == prefijoNavegador || strings.HasPrefix(ruta, prefijoNavegador+"/")
}

func (n *Navegador) atender(w http.ResponseWriter, r *http.Request, ip netip.Addr) {
	ruta := r.URL.Path
	// Su inicio y su lista de juegos se reemplazan por el menú (también al terminar el
	// stream, que vuelve a su inicio).
	if ruta == prefijoNavegador || ruta == prefijoNavegador+"/" || ruta == prefijoNavegador+"/index.html" {
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}
	if !mismoSitio(r) {
		w.Header().Set("Connection", "close")
		errorJSON(w, 403, "otro_sitio")
		return
	}
	if !deMiCuenta(r, ip) && !sesiones.valida(token(r)) {
		if strings.HasSuffix(ruta, ".html") {
			http.Redirect(w, r, "/", http.StatusFound) // a entrar al menú
		} else {
			errorJSON(w, 401, "sesion")
		}
		return
	}
	n.proxy.ServeHTTP(w, r)
}

// mismoSitio: el pedido sale de esta misma página, no de otro sitio abierto en un equipo
// de la cuenta (que entraría sin contraseña). Las galletas del menú no alcanzan: el
// equipo de la cuenta entra por su IP. Sin esto, cualquier página podría, por ejemplo,
// abrir un juego en la PC.
func mismoSitio(r *http.Request) bool {
	// Los navegadores de ahora dicen de dónde sale cada pedido; «none» = lo escribió la persona.
	if sitio := r.Header.Get("Sec-Fetch-Site"); sitio != "" && sitio != "same-origin" && sitio != "none" {
		return false
	}
	// Los que cambian algo (y el WebSocket del stream) tienen que traer el origen propio.
	cambia := r.Method != "GET" && r.Method != "HEAD"
	if cambia || strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		origen, err := url.Parse(r.Header.Get("Origin"))
		return err == nil && origen.Host != "" && strings.EqualFold(origen.Host, r.Host)
	}
	return true
}

// vestirStream le agrega a su página del stream el estilo y los textos del menú.
func vestirStream(respuesta *http.Response) error {
	if respuesta.Request.URL.Path != paginaStream || respuesta.StatusCode != http.StatusOK ||
		respuesta.Header.Get("Content-Encoding") != "" {
		return nil
	}
	cuerpo, err := io.ReadAll(io.LimitReader(respuesta.Body, 1<<20))
	respuesta.Body.Close()
	if err != nil {
		return err
	}
	if i := bytes.LastIndex(cuerpo, []byte("</head>")); i >= 0 {
		cuerpo = append(cuerpo[:i:i], append([]byte(estiloStream), cuerpo[i:]...)...)
	}
	respuesta.Body = io.NopCloser(bytes.NewReader(cuerpo))
	respuesta.ContentLength = int64(len(cuerpo))
	respuesta.Header.Set("Content-Length", strconv.Itoa(len(cuerpo)))
	respuesta.Header.Del("ETag")
	return nil
}

// ------------------------------------------------------------ emparejar sola

// preparar deja a moonlight-web-stream con esta PC agregada y emparejada con Sunshine
// (como hace la app con su PIN), así el navegador anda sin configurar nada. Si no puede
// todavía (Sunshine o moonlight-web arrancando, o sin el acceso a Sunshine guardado),
// vuelve a probar: cada 15 s los primeros minutos y después cada dos minutos.
func (n *Navegador) preparar() {
	time.Sleep(5 * time.Second) // que terminen de arrancar
	for intento := 0; ; intento++ {
		err := n.emparejar()
		if err == nil {
			return
		}
		if intento%15 == 0 {
			log.Printf("navegador: todavía sin emparejar con Sunshine: %v", err)
		}
		// Seguido los primeros minutos (al instalar, moonlight-web arranca después del host).
		if intento < 12 {
			time.Sleep(15 * time.Second)
		} else {
			time.Sleep(2 * time.Minute)
		}
	}
}

// pedirNavegador habla con su API como el usuario del navegador.
func (n *Navegador) pedirNavegador(cliente *http.Client, metodo, ruta string, cuerpo any) (*http.Response, error) {
	var datos io.Reader
	if cuerpo != nil {
		crudo, _ := json.Marshal(cuerpo)
		datos = bytes.NewReader(crudo)
	}
	pedido, err := http.NewRequest(metodo, n.destino.JoinPath(prefijoNavegador, "api", ruta).String(), datos)
	if err != nil {
		return nil, err
	}
	pedido.Header.Set(encabezadoNavegador, *usuarioNavegador)
	if cuerpo != nil {
		pedido.Header.Set("Content-Type", "application/json")
	}
	respuesta, err := cliente.Do(pedido)
	if err == nil && respuesta.StatusCode >= 400 {
		respuesta.Body.Close()
		return nil, fmt.Errorf("%s %s: HTTP %d", metodo, ruta, respuesta.StatusCode)
	}
	return respuesta, err
}

// primeraLinea: sus respuestas «en partes» mandan un JSON por línea.
func primeraLinea(lector *bufio.Reader, dato any) error {
	linea, err := lector.ReadBytes('\n')
	if len(bytes.TrimSpace(linea)) == 0 {
		if err == nil {
			err = io.ErrUnexpectedEOF
		}
		return err
	}
	return json.Unmarshal(linea, dato)
}

type pcNavegador struct {
	ID      int64  `json:"host_id"`
	Paired  string `json:"paired"`
	Address string `json:"address"`
}

func (n *Navegador) emparejar() error {
	cliente := &http.Client{Timeout: 90 * time.Second}
	respuesta, err := n.pedirNavegador(cliente, "GET", "hosts", nil)
	if err != nil {
		return err
	}
	var pcs struct {
		Hosts []pcNavegador `json:"hosts"`
	}
	err = primeraLinea(bufio.NewReader(respuesta.Body), &pcs)
	respuesta.Body.Close()
	if err != nil {
		return err
	}
	var pc *pcNavegador
	for i := range pcs.Hosts {
		if pcs.Hosts[i].Paired == "Paired" {
			return nil // listo
		}
		pc = &pcs.Hosts[i]
	}
	if pc == nil {
		// Esta misma PC: Sunshine escucha en 127.0.0.1 (47989 es su puerto de siempre).
		respuesta, err := n.pedirNavegador(cliente, "POST", "host", map[string]any{"address": "127.0.0.1", "http_port": 47989})
		if err != nil {
			return err
		}
		var agregada struct {
			Host pcNavegador `json:"host"`
		}
		err = json.NewDecoder(respuesta.Body).Decode(&agregada)
		respuesta.Body.Close()
		if err != nil {
			return err
		}
		pc = &agregada.Host
	}
	if !sunshine.tieneCred() {
		return errors.New("falta el acceso a Sunshine")
	}

	// Pide emparejar: contesta primero el PIN y, al terminar, el resultado.
	respuesta, err = n.pedirNavegador(cliente, "POST", "pair", map[string]any{"host_id": pc.ID})
	if err != nil {
		return err
	}
	defer respuesta.Body.Close()
	lector := bufio.NewReader(respuesta.Body)
	var pin struct {
		Pin string `json:"Pin"`
	}
	if err := primeraLinea(lector, &pin); err != nil || pin.Pin == "" {
		return fmt.Errorf("sin PIN para emparejar (%v)", err)
	}
	// Sunshine anota el pedido pendiente; se le da el PIN como en su página.
	for intento := 0; ; intento++ {
		dato, err := sunshine.pedir("GET", "/api/pin", nil)
		if err != nil {
			return err
		}
		pendientes, _ := lista(dato, "pairings").([]any)
		if len(pendientes) > 0 {
			id := ""
			for _, p := range pendientes {
				if m, ok := p.(map[string]any); ok {
					if nombre, _ := m["name"].(string); id == "" || strings.Contains(strings.ToLower(nombre), "cloudgaming") {
						id, _ = m["id"].(string)
					}
				}
			}
			if _, err := sunshine.pedir("POST", "/api/pin", map[string]string{"pairing_id": id, "pin": pin.Pin, "name": "CloudGaming Web"}); err != nil {
				return err
			}
			break
		}
		if intento >= 20 {
			return errors.New("Sunshine no recibió el pedido para emparejar")
		}
		time.Sleep(time.Second)
	}
	resultado, _ := lector.ReadBytes('\n')
	if !bytes.Contains(resultado, []byte(`"Paired"`)) {
		return fmt.Errorf("no se emparejó: %s", bytes.TrimSpace(resultado))
	}
	log.Printf("navegador: emparejado con Sunshine")
	return nil
}
