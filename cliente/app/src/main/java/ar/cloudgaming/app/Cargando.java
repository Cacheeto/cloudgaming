package ar.cloudgaming.app;

import android.app.Activity;
import android.content.pm.PackageManager;
import android.content.res.ColorStateList;
import android.graphics.Typeface;
import android.graphics.drawable.GradientDrawable;
import android.os.Handler;
import android.os.Looper;
import android.os.SystemClock;
import android.text.TextUtils;
import android.util.TypedValue;
import android.view.Gravity;
import android.view.View;
import android.view.ViewGroup;
import android.widget.FrameLayout;
import android.widget.LinearLayout;
import android.widget.ProgressBar;
import android.widget.TextView;

import org.json.JSONObject;

import java.io.ByteArrayOutputStream;
import java.io.InputStream;
import java.net.HttpURLConnection;
import java.net.URL;
import java.net.URLEncoder;
import java.util.regex.Pattern;

/**
 * Pantalla de carga mientras la PC abre un juego: tapa el stream con el nombre del juego,
 * para que no se vea Steam preparándolo, el escritorio o una ventana a medio abrir. Con el
 * escritorio no aparece (ahí la idea es ver el escritorio).
 *
 * Desde que conecta el stream le pregunta al panel cada segundo si el juego ya abrió
 * (GET /api/app?nombre=…, ver host/juegos.go): se va cuando el juego tiene su ventana en
 * la PC; si solo se sabe que arrancó, diez segundos después; si el panel no sabe reconocer
 * esa app, a los doce. Tocar la pantalla o apretar un botón la saca en el momento.
 */
public final class Cargando {
    private static final Pattern ESCRITORIO = Pattern.compile("desktop|escritorio", Pattern.CASE_INSENSITIVE);

    private static final long CONSULTA_MS = 1000;
    private static final long TRAS_VENTANA_MS = 1500;   // que la ventana alcance a dibujarse
    private static final long SIN_VENTANA_MS = 10000;   // arrancó, pero su ventana no se puede ver
    private static final long DESCONOCIDO_MS = 12000;   // el panel no sabe reconocer esta app
    private static final long TARDA_MS = 25000;         // a partir de acá se avisa que tarda
    private static final long MAXIMO_MS = 120000;

    // Los colores del menú (estilo.css, tono 222).
    private static final int FONDO_1 = 0xFF1D3A7C;
    private static final int FONDO_2 = 0xFF0B1938;
    private static final int FONDO_3 = 0xFF030915;
    private static final int BRILLO = 0xFFA3BFFF;
    private static final int TEXTO = 0xFFF3F6FF;
    private static final int TEXTO_2 = 0xA8E6EDFF;
    private static final int TEXTO_3 = 0x6BE6EDFF;

    private final Activity actividad;
    private final String app;
    private final String panel;
    private final Handler principal = new Handler(Looper.getMainLooper());
    private FrameLayout vista;
    private TextView estado;
    private TextView ayuda;
    private long conectadoEn;
    private long abiertoEn;
    private long ventanaEn;
    private boolean avisoTarda;
    private volatile boolean terminado;

    private Cargando(Activity actividad, String app) {
        this.actividad = actividad;
        this.app = app;
        this.panel = MiPc.panel(actividad);
    }

    /** La muestra si lo que se abre es un juego (no el escritorio). Si no, devuelve null. */
    public static Cargando mostrarSiEsJuego(Activity actividad, String app) {
        if (app == null || app.trim().isEmpty() || ESCRITORIO.matcher(app).find()) {
            return null;
        }
        Cargando cargando = new Cargando(actividad, app);
        cargando.armar();
        return cargando;
    }

    /** Todavía tapa el stream. */
    public boolean visible() {
        return vista != null && !terminado;
    }

    /** Conectó el stream: la PC ya preparó todo y lanzó el juego. Desde acá se pregunta. */
    public void conectado() {
        if (terminado || conectadoEn != 0) {
            return;
        }
        conectadoEn = SystemClock.elapsedRealtime();
        poner("Abriendo el juego en la PC…");
        Thread hilo = new Thread(this::consultar, "Cargando");
        hilo.setDaemon(true);
        hilo.start();
    }

    /** Se va con un fundido (al tocar, al apretar un botón o cuando el juego ya está). */
    public void ocultar() {
        if (terminado) {
            return;
        }
        terminado = true;
        final View v = vista;
        if (v == null) {
            return;
        }
        v.animate().alpha(0f).setDuration(350).withEndAction(() -> {
            ViewGroup padre = (ViewGroup) v.getParent();
            if (padre != null) {
                padre.removeView(v);
            }
        });
    }

    /** La actividad se cierra: deja de preguntar. */
    public void terminar() {
        terminado = true;
    }

    // ---------------------------------------------------------------- consultas

    private void consultar() {
        while (!terminado) {
            boolean respondio = false, conocido = false, abierto = false, ventana = false;
            if (panel != null) {
                try {
                    JSONObject r = new JSONObject(pedir(panel + "api/app?nombre=" + URLEncoder.encode(app, "UTF-8")));
                    respondio = true;
                    conocido = r.optBoolean("conocido");
                    abierto = r.optBoolean("abierto");
                    ventana = r.optBoolean("ventana");
                } catch (Exception e) {
                    // Sin respuesta: cuenta como «no se sabe» y se va por tiempo
                }
            }
            final boolean fRespondio = respondio, fConocido = conocido, fAbierto = abierto, fVentana = ventana;
            principal.post(() -> evaluar(fRespondio && fConocido, fAbierto, fVentana));
            SystemClock.sleep(CONSULTA_MS);
        }
    }

    private static String pedir(String direccion) throws Exception {
        HttpURLConnection conexion = (HttpURLConnection) new URL(direccion).openConnection();
        conexion.setConnectTimeout(3000);
        conexion.setReadTimeout(3000);
        try (InputStream entrada = conexion.getInputStream()) {
            ByteArrayOutputStream salida = new ByteArrayOutputStream();
            byte[] buffer = new byte[1024];
            for (int n; (n = entrada.read(buffer)) > 0; ) {
                salida.write(buffer, 0, n);
            }
            return salida.toString("UTF-8");
        } finally {
            conexion.disconnect();
        }
    }

    private void evaluar(boolean conocido, boolean abierto, boolean ventana) {
        if (terminado) {
            return;
        }
        long ahora = SystemClock.elapsedRealtime();
        if (ventana && ventanaEn == 0) {
            ventanaEn = ahora;
            poner("¡Listo!");
        } else if (abierto && abiertoEn == 0 && ventanaEn == 0) {
            abiertoEn = ahora;
            poner("El juego está arrancando…");
        }
        if (!avisoTarda && abiertoEn == 0 && ventanaEn == 0 && conocido && ahora - conectadoEn >= TARDA_MS) {
            avisoTarda = true;
            poner("Está tardando más de lo normal");
            ayuda.setText(esTele() ? "Apretá un botón para ver qué pasa en la PC"
                    : "Tocá la pantalla o apretá un botón para ver qué pasa en la PC");
            ayuda.setTextColor(TEXTO_2);
        }
        boolean listo = (ventanaEn != 0 && ahora - ventanaEn >= TRAS_VENTANA_MS)
                || (abiertoEn != 0 && ahora - abiertoEn >= SIN_VENTANA_MS)
                || (!conocido && ahora - conectadoEn >= DESCONOCIDO_MS)
                || ahora - conectadoEn >= MAXIMO_MS;
        if (listo) {
            ocultar();
        }
    }

    // ------------------------------------------------------------------- vista

    private void armar() {
        vista = new FrameLayout(actividad);
        vista.setBackground(new GradientDrawable(GradientDrawable.Orientation.TL_BR,
                new int[]{FONDO_1, FONDO_2, FONDO_3}));
        // Toda la pantalla: los toques no llegan al stream, y uno la saca.
        vista.setClickable(true);
        vista.setFocusable(false);
        vista.setOnClickListener(v -> ocultar());

        LinearLayout columna = new LinearLayout(actividad);
        columna.setOrientation(LinearLayout.VERTICAL);
        columna.setGravity(Gravity.CENTER_HORIZONTAL);
        int margen = dp(32);
        columna.setPadding(margen, 0, margen, 0);

        TextView marca = texto("CLOUDGAMING", 12, BRILLO);
        marca.setLetterSpacing(0.18f);
        marca.setTypeface(Typeface.DEFAULT_BOLD);
        columna.addView(marca);

        TextView nombre = texto(app, 28, TEXTO);
        nombre.setTypeface(Typeface.create("sans-serif-medium", Typeface.NORMAL));
        nombre.setMaxLines(2);
        nombre.setEllipsize(TextUtils.TruncateAt.END);
        LinearLayout.LayoutParams lpNombre = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        lpNombre.topMargin = dp(8);
        columna.addView(nombre, lpNombre);

        ProgressBar rueda = new ProgressBar(actividad);
        rueda.setIndeterminate(true);
        rueda.setIndeterminateTintList(ColorStateList.valueOf(BRILLO));
        LinearLayout.LayoutParams lpRueda = new LinearLayout.LayoutParams(dp(44), dp(44));
        lpRueda.topMargin = dp(28);
        columna.addView(rueda, lpRueda);

        estado = texto("Preparando la PC…", 15, TEXTO_2);
        LinearLayout.LayoutParams lpEstado = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        lpEstado.topMargin = dp(18);
        columna.addView(estado, lpEstado);

        vista.addView(columna, new FrameLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.WRAP_CONTENT, Gravity.CENTER));

        ayuda = texto(esTele() ? "Apretá un botón para ver la pantalla ya"
                : "Tocá la pantalla o apretá un botón para verla ya", 13, TEXTO_3);
        FrameLayout.LayoutParams lpAyuda = new FrameLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT,
                ViewGroup.LayoutParams.WRAP_CONTENT, Gravity.BOTTOM | Gravity.CENTER_HORIZONTAL);
        lpAyuda.bottomMargin = dp(28);
        vista.addView(ayuda, lpAyuda);

        // Arriba de todo lo de Game (el stream y sus cartelitos).
        ((ViewGroup) actividad.findViewById(android.R.id.content)).addView(vista,
                new FrameLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT));
    }

    private void poner(String texto) {
        if (estado != null) {
            estado.setText(texto);
        }
    }

    private TextView texto(String texto, int sp, int color) {
        TextView t = new TextView(actividad);
        t.setText(texto);
        t.setTextSize(TypedValue.COMPLEX_UNIT_SP, sp);
        t.setTextColor(color);
        t.setGravity(Gravity.CENTER);
        return t;
    }

    private boolean esTele() {
        return actividad.getPackageManager().hasSystemFeature(PackageManager.FEATURE_LEANBACK);
    }

    private int dp(int valor) {
        return Math.round(valor * actividad.getResources().getDisplayMetrics().density);
    }
}
