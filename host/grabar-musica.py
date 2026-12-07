#!/usr/bin/env python3
"""Graba la música del menú en web/musica.ogg (la versión liviana que suena en la tele).

Usa el mismo motor de web/musica.js, en un Chromium sin ventana (OfflineAudioContext,
más rápido que en tiempo real), y lo pasa a Opus con opusenc.

El archivo empalma: se graban VUELTAS vueltas enteras de los acordes y la cola que queda
sonando al final (el último acorde apagándose, el eco y la reverb) se suma al principio,
que es lo que pasaría en vivo. El filtro que «respira» se ajusta para dar vueltas enteras
en ese largo. Así, en bucle, no se nota dónde vuelve a empezar.

    host/grabar-musica.py            # usa el Chromium de Flathub (org.chromium.Chromium)
"""
import http.server
import os
import shutil
import subprocess
import sys
import tempfile
import threading

AQUI = os.path.dirname(os.path.abspath(__file__))
WEB = os.path.join(AQUI, 'web')
SALIDA = os.path.join(WEB, 'musica.ogg')
VUELTAS = 4        # vueltas de los 4 acordes (9,6 s cada uno): 153,6 s
KBPS = 64

PAGINA = """<!doctype html><meta charset="utf-8"><script src="musica.js"></script><script>
(async () => {
  const sr = 48000, vuelta = MUSICA.duracion * MUSICA.acordes.length, largo = vuelta * %(vueltas)d, cola = 12;
  // Vueltas enteras del filtro en el largo del archivo, para que empalme.
  MUSICA.respiracion = Math.max(1, Math.round(largo * MUSICA.respiracion)) / largo;
  const c = new OfflineAudioContext(2, Math.ceil((largo + cola) * sr), sr);
  const motor = motorMusica(c, c.destination);
  for (let t = 0; t < largo - 1e-6; t += MUSICA.duracion) motor.bloque(t);
  const sonido = await c.startRendering();
  const n = Math.round(largo * sr);
  const canales = [0, 1].map(i => {
    const todo = sonido.getChannelData(i), parte = todo.slice(0, n);
    for (let j = n; j < todo.length; j++) parte[j - n] += todo[j];
    return parte;
  });
  let pico = 0;
  for (const ch of canales) for (const v of ch) pico = Math.max(pico, Math.abs(v));
  const escala = pico > 0.95 ? 0.95 / pico : 1;
  // WAV de 16 bits.
  const datos = new DataView(new ArrayBuffer(44 + n * 4));
  const texto = (pos, s) => [...s].forEach((ch, k) => datos.setUint8(pos + k, ch.charCodeAt(0)));
  texto(0, 'RIFF'); datos.setUint32(4, 36 + n * 4, true); texto(8, 'WAVEfmt ');
  datos.setUint32(16, 16, true); datos.setUint16(20, 1, true); datos.setUint16(22, 2, true);
  datos.setUint32(24, sr, true); datos.setUint32(28, sr * 4, true); datos.setUint16(32, 4, true);
  datos.setUint16(34, 16, true); texto(36, 'data'); datos.setUint32(40, n * 4, true);
  for (let j = 0; j < n; j++) for (let i = 0; i < 2; i++) {
    datos.setInt16(44 + (j * 2 + i) * 2, Math.max(-1, Math.min(1, canales[i][j] * escala)) * 32767, true);
  }
  await fetch('resultado?pico=' + pico.toFixed(3), { method: 'POST', body: datos.buffer });
})().catch(e => fetch('resultado?error=' + encodeURIComponent(e), { method: 'POST' }));
</script>"""


def main():
    if not shutil.which('opusenc'):
        sys.exit('Falta opusenc (paquete opus-tools).')
    hecho = threading.Event()
    resultado = {}

    class Atender(http.server.BaseHTTPRequestHandler):
        def do_GET(self):
            if self.path == '/':
                cuerpo = (PAGINA % {'vueltas': VUELTAS}).encode()
            elif self.path == '/musica.js':
                cuerpo = open(os.path.join(WEB, 'musica.js'), 'rb').read()
            else:
                self.send_error(404)
                return
            self.send_response(200)
            self.send_header('Content-Type', 'text/html' if self.path == '/' else 'text/javascript')
            self.send_header('Content-Length', str(len(cuerpo)))
            self.end_headers()
            self.wfile.write(cuerpo)

        def do_POST(self):
            largo = int(self.headers.get('Content-Length') or 0)
            resultado['consulta'] = self.path
            resultado['wav'] = self.rfile.read(largo)
            self.send_response(204)
            self.end_headers()
            hecho.set()

        def log_message(self, *args):
            pass

    servidor = http.server.HTTPServer(('127.0.0.1', 0), Atender)
    threading.Thread(target=servidor.serve_forever, daemon=True).start()
    url = f'http://127.0.0.1:{servidor.server_port}/'
    with tempfile.TemporaryDirectory() as perfil:
        chromium = subprocess.Popen(
            ['flatpak', 'run', f'--filesystem={perfil}', 'org.chromium.Chromium', '--headless=new',
             f'--user-data-dir={perfil}', '--autoplay-policy=no-user-gesture-required',
             '--remote-debugging-port=0', url],
            stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        try:
            if not hecho.wait(300):
                sys.exit('Chromium no terminó de grabar en 5 minutos.')
        finally:
            chromium.terminate()
            chromium.wait(10)
    servidor.shutdown()
    if 'error' in resultado['consulta']:
        sys.exit(f'Falló en la página: {resultado["consulta"]}')
    with tempfile.NamedTemporaryFile(suffix='.wav') as wav:
        wav.write(resultado['wav'])
        wav.flush()
        subprocess.run(['nice', '-n', '19', 'opusenc', '--quiet', '--bitrate', str(KBPS), '--music',
                        '--title', 'CloudGaming - música del menú', wav.name, SALIDA], check=True)
    print(f'Listo: {SALIDA} ({os.path.getsize(SALIDA) / 1e6:.1f} MB, {resultado["consulta"]})')


if __name__ == '__main__':
    main()
