'use strict';
/* La página del stream de moonlight-web-stream con la cara de CloudGaming.

   El host la inyecta en su stream.html (ver host/navegador.go), junto con navegador.css.
   No toca cómo funciona el stream: traduce sus textos al castellano, rearma su barra
   lateral como las hojas del menú (ícono, título y explicación) y le suma un encabezado
   con el juego y «Terminar sesión». Como sus textos pueden cambiar después (por ejemplo
   al conectar), mira los cambios de la página y los vuelve a acomodar. */

(() => {
  // El color que eligió la persona en el menú (lo anota app.js al aplicar el tema).
  try {
    const tono = localStorage.getItem('panel-tono');
    if (tono) document.documentElement.style.setProperty('--h', tono);
  } catch { /* sin almacenamiento: queda el azul */ }
  document.documentElement.lang = 'es';

  const ICONOS = {
    menu: '<path d="M4.5 7h15M4.5 12h15M4.5 17h15"/>',
    cerrar: '<path d="M6 6l12 12M18 6 6 18"/>',
    teclado: '<rect x="2.5" y="6" width="19" height="12.5" rx="2"/><path d="M8 15h8"/><circle cx="6.5" cy="9.8" r=".9"/><circle cx="10.2" cy="9.8" r=".9"/><circle cx="13.8" cy="9.8" r=".9"/><circle cx="17.5" cy="9.8" r=".9"/><circle cx="6.5" cy="12.6" r=".9"/><circle cx="17.5" cy="12.6" r=".9"/>',
    tecla: '<rect x="5" y="5" width="14" height="14" rx="3"/><path d="M9.5 15V9h3a2 2 0 0 1 0 4h-3"/>',
    mouse: '<rect x="6.5" y="3" width="11" height="18" rx="5.5"/><path d="M12 7v3.5"/>',
    expandir: '<path d="M4 9V4h5M20 9V4h-5M4 15v5h5M20 15v5h-5"/>',
    barras: '<path d="M3.5 20.5h17"/><rect x="5.5" y="12" width="3" height="6" rx=".6"/><rect x="10.5" y="7" width="3" height="11" rx=".6"/><rect x="15.5" y="10" width="3" height="8" rx=".6"/>',
    salir: '<path d="M14 4.5h4.5A1.5 1.5 0 0 1 20 6v12a1.5 1.5 0 0 1-1.5 1.5H14"/><path d="M10 8l-4 4 4 4M6 12h9"/>',
    apagar: '<path d="M12 3v8"/><path d="M6.6 6.3a8 8 0 1 0 10.8 0"/>',
  };
  const icono = nombre => `<svg viewBox="0 0 24 24" aria-hidden="true">${ICONOS[nombre]}</svg>`;
  const escapar = texto => texto.replace(/[&<>"]/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;' })[c]);

  // Sus botones de la barra: título, explicación e ícono.
  const BOTONES = {
    'Send Keycode': ['Mandar una tecla', 'F1, Windows, Impr Pant y otras especiales', 'tecla'],
    'Lock Mouse': ['Capturar el mouse', 'Para juegos de cámara libre · Esc lo suelta', 'mouse'],
    'Keyboard': ['Teclado en pantalla', 'Para escribir sin teclado', 'teclado'],
    'Hide Keyboard': ['Ocultar el teclado', '', 'teclado'],
    'Fullscreen': ['Pantalla completa', 'Entrar o salir', 'expandir'],
    'Stats': ['Estadísticas', 'Cuadros, demora y pérdidas', 'barras'],
    'Exit': ['Volver al menú', 'El juego sigue abierto en la PC', 'salir'],
  };

  // Sus listas, por el valor de cada opción (el texto se repite entre listas).
  const OPCIONES = {
    mouseMode: {
      relative: 'Relativo · para juegos',
      follow: 'Sigue al puntero · para el escritorio',
      localCursor: 'Con el cursor de este equipo',
      pointAndDrag: 'Señalar y arrastrar',
    },
    touchMode: {
      touch: 'Táctil · los toques llegan como toques',
      mouseRelative: 'Touchpad · el dedo mueve el mouse',
      localCursor: 'Con el cursor de este equipo',
      pointAndDrag: 'Señalar y arrastrar',
    },
  };
  const ETIQUETAS = { mouseMode: 'Mouse', touchMode: 'Pantalla táctil' };

  // Lo demás que muestra: avisos, ventanas y pasos de la conexión.
  const TEXTOS = {
    'Connecting': 'Conectando…',
    'Connection Complete': 'Conectado',
    'Show Logs': 'Ver el registro',
    'Hide Logs': 'Ocultar el registro',
    'Close': 'Cerrar',
    'Ok': 'Aceptar',
    'Cancel': 'Cancelar',
    'Enter fullscreen now?': '¿Pasar a pantalla completa?',
    'Fullscreen is not supported by your browser!': 'Este navegador no permite la pantalla completa.',
    "To exit Fullscreen you'll have to hold ESC for a few seconds.": 'Para salir de la pantalla completa, mantené apretado Esc unos segundos.',
    'Pointer Lock not supported': 'Este navegador no deja capturar el mouse.',
    'No Host or no App Id found': 'Falta la PC o el juego.',
    'Select Keycode': 'Elegí la tecla',
    'Search': 'Buscar',
  };

  // Pasos de la conexión: van apareciendo en su ventana, en inglés técnico (estos son
  // los de moonlight-web-stream 3.0.2). Se cuentan en castellano; lo que no está acá
  // (un error, por ejemplo) queda como vino, y el detalle sigue en «Ver el registro».
  const PASOS = [
    [/^(Received WebRTC Config|Using ice servers|Selecting pipeline)/, 'Preparando la conexión…'],
    [/^(Creating webrtc offer|Setting webrtc local description|successfully generated webrtc sdp)/, 'Preparando el stream…'],
    [/^(starting ice candidate sender|sending ice candidate|received remote ice candidate|ice gathering finished)/, 'Buscando el mejor camino hasta la PC…'],
    [/^Sending Offer and waiting for Answer/, 'Esperando a la PC…'],
    [/^(Got Response|received whep response)/, 'La PC respondió…'],
    [/^Server responded with extensions/, 'Abriendo el juego…'],
    [/^(received track with label|Setting new transport|received data channel|failed to determine codec using stats)/, 'Recibiendo la imagen y el sonido…'],
    [/^(connected successfully|Supported (Pipes|Audio Players)|Building (audio|video) pipeline|Trying to build|Using (video|audio) pipeline)/, 'Conectado, armando la imagen…'],
  ];

  function traducirTexto(nodo) {
    const original = nodo.nodeValue;
    const limpio = original.trim();
    if (!limpio) return;
    let nuevo = TEXTOS[limpio];
    if (!nuevo && limpio.startsWith('Server: ')) nuevo = `La PC dice: ${limpio.slice(8)}`;
    if (!nuevo && nodo.parentElement?.matches('.modal-video-connect > p') && !limpio.includes('\n')) {
      nuevo = PASOS.find(([patron]) => patron.test(limpio))?.[1];
    }
    if (nuevo) nodo.nodeValue = original.replace(limpio, nuevo);
  }

  function decorarBoton(boton) {
    const texto = boton.textContent.trim();
    const datos = BOTONES[texto];
    if (!datos) return;
    const [titulo, sub, nombreIcono] = datos;
    boton.classList.add('cg-opcion');
    if (texto === 'Exit') boton.classList.add('cg-volver');
    boton.innerHTML = `${icono(nombreIcono)}<span><b>${titulo}</b>${sub ? `<small>${sub}</small>` : ''}</span>`;
  }

  function decorarLista(lista) {
    const opciones = OPCIONES[lista.id];
    if (!opciones) return;
    for (const opcion of lista.options) {
      if (opciones[opcion.value] && opcion.textContent !== opciones[opcion.value]) opcion.textContent = opciones[opcion.value];
    }
    const etiqueta = document.querySelector(`label[for="${lista.id}"]`);
    if (etiqueta && etiqueta.textContent !== ETIQUETAS[lista.id]) etiqueta.textContent = ETIQUETAS[lista.id];
  }

  // Encabezado de la barra: qué se está jugando (el menú lo pasa en la dirección).
  function encabezado(barra) {
    if (barra.querySelector('.cg-cabecera')) return;
    const juego = new URLSearchParams(location.search).get('juego');
    const cabecera = document.createElement('div');
    cabecera.className = 'cg-cabecera';
    cabecera.innerHTML = `<small>CloudGaming</small><b>${escapar(juego || 'En juego')}</b>`;
    barra.prepend(cabecera);
  }

  // «Terminar sesión»: como en la app, cierra el juego en la PC (pide confirmar tocando dos veces).
  function botonTerminar(botones) {
    if (botones.querySelector('.cg-terminar')) return;
    const boton = document.createElement('button');
    boton.className = 'cg-opcion cg-terminar';
    const pintar = (titulo, sub) => { boton.innerHTML = `${icono('apagar')}<span><b>${titulo}</b><small>${sub}</small></span>`; };
    pintar('Terminar sesión', 'Cierra el juego en la PC');
    let armado = 0;
    boton.addEventListener('click', async () => {
      if (!armado) {
        boton.classList.add('cg-armado');
        pintar('¿Terminar la sesión?', 'Tocá de nuevo para cerrar el juego');
        armado = setTimeout(() => {
          armado = 0;
          boton.classList.remove('cg-armado');
          pintar('Terminar sesión', 'Cierra el juego en la PC');
        }, 4000);
        return;
      }
      clearTimeout(armado);
      boton.disabled = true;
      pintar('Terminando…', 'Cerrando el juego en la PC');
      try {
        await fetch('/api/accion', {
          method: 'POST',
          headers: { 'X-Panel': '1', 'Content-Type': 'application/json' },
          body: JSON.stringify({ accion: 'cerrar_app' }),
        });
      } catch { /* igual se vuelve al menú */ }
      location.replace('/');
    });
    botones.append(boton);
  }

  // El botón que abre y cierra la barra.
  function decorarAbridor(boton) {
    if (boton.querySelector('.cg-abrir')) return;
    boton.setAttribute('aria-label', 'Menú del juego');
    boton.insertAdjacentHTML('beforeend',
      `<span class="cg-abrir">${icono('menu')}</span><span class="cg-cerrar">${icono('cerrar')}</span>`);
  }

  function acomodar(raiz) {
    if (raiz.nodeType === Node.TEXT_NODE) {
      traducirTexto(raiz);
      return;
    }
    if (raiz.nodeType !== Node.ELEMENT_NODE) return;
    const caminante = document.createTreeWalker(raiz, NodeFilter.SHOW_TEXT);
    for (let nodo = caminante.nextNode(); nodo; nodo = caminante.nextNode()) traducirTexto(nodo);
    const todos = el => [...(raiz.matches?.(el) ? [raiz] : []), ...raiz.querySelectorAll(el)];
    todos('#sidebar-parent button, #sidebar-parent .sidebar-stream-buttons button').forEach(decorarBoton);
    todos('select').forEach(decorarLista);
    todos('#sidebar-button').forEach(decorarAbridor);
    todos('.sidebar-stream').forEach(encabezado);
    todos('.sidebar-stream-buttons').forEach(botonTerminar);
  }

  // Lo que se arma acá también dispara cambios, pero ya en castellano: no coincide con
  // nada de lo de arriba y no vuelve a tocarse.
  const observador = new MutationObserver(cambios => {
    for (const cambio of cambios) {
      if (cambio.type === 'characterData') {
        traducirTexto(cambio.target);
        continue;
      }
      for (const nodo of cambio.addedNodes) acomodar(nodo);
      // Cambió el texto de un botón (innerText): se vuelve a armar.
      if (cambio.target.tagName === 'BUTTON') decorarBoton(cambio.target);
    }
  });

  function empezar() {
    acomodar(document.body);
    observador.observe(document.body, { childList: true, subtree: true, characterData: true });
  }

  if (document.body) empezar();
  else document.addEventListener('DOMContentLoaded', empezar);
})();
