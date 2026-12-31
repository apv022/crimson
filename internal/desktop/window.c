//go:build desktop && linux

#include "window.h"

#include <glob.h>
#include <gtk/gtk.h>
#include <signal.h>
#include <stdlib.h>
#include <string.h>
#include <webkit2/webkit2.h>

#define MAX_CRASH_RELOADS 3

static GtkWidget *window;
static const char *app_origin;
static int result;
static int crashes;

/* The Go runtime aborts if a signal arrives on a goroutine stack and a C
 * library installed the handler without SA_ONSTACK, so add the flag to any such
 * handler. SIGUSR1 is left alone: JavaScriptCore uses it to scan thread stacks
 * and needs its handler on the normal stack. */
static void fix_signal_handlers(void) {
	for (int sig = 1; sig < 32; sig++) {
		struct sigaction sa;
		if (sig == SIGUSR1 || sigaction(sig, NULL, &sa) != 0)
			continue;
		if (sa.sa_handler == SIG_DFL || sa.sa_handler == SIG_IGN || (sa.sa_flags & SA_ONSTACK))
			continue;
		sa.sa_flags |= SA_ONSTACK;
		sigaction(sig, &sa, NULL);
	}
}

/* Without a GPU, WebKit's OpenGL compositing is emulated on the CPU, which costs
 * far more memory and CPU than plain software drawing. So use it only when the
 * kernel offers a render device. WEBKITWINDOW_GPU=0 or 1 overrides the check,
 * for example on a machine whose graphics driver draws a blank window. */
static gboolean use_gpu(void) {
	const char *choice = getenv("WEBKITWINDOW_GPU");
	if (choice && *choice)
		return strcmp(choice, "0") != 0;
	glob_t found;
	gboolean ok = glob("/dev/dri/renderD*", 0, NULL, &found) == 0;
	globfree(&found);
	return ok;
}

/* True if uri is the origin itself or anything below it. The check on the next
 * character stops "http://127.0.0.1:80" from matching "http://127.0.0.1:8080". */
static gboolean is_app_uri(const char *uri) {
	if (g_str_has_prefix(uri, "blob:"))
		uri += strlen("blob:");
	size_t n = strlen(app_origin);
	return strncmp(uri, app_origin, n) == 0 && (uri[n] == '\0' || strchr("/?#", uri[n]));
}

static gboolean is_external_uri(const char *uri) {
	return g_str_has_prefix(uri, "http://") || g_str_has_prefix(uri, "https://") ||
	       g_str_has_prefix(uri, "mailto:");
}

/* Passes the address as one argument, so no shell ever sees it. */
static void open_external(const char *uri) {
	char *argv[] = {"xdg-open", (char *)uri, NULL};
	GError *error = NULL;
	if (!g_spawn_async(NULL, argv, NULL,
	                   G_SPAWN_SEARCH_PATH | G_SPAWN_STDOUT_TO_DEV_NULL | G_SPAWN_STDERR_TO_DEV_NULL,
	                   NULL, NULL, NULL, &error)) {
		g_warning("could not open the system browser: %s", error->message);
		g_error_free(error);
	}
}

static gboolean on_decide_policy(WebKitWebView *view, WebKitPolicyDecision *decision,
                                 WebKitPolicyDecisionType type, gpointer data) {
	if (type == WEBKIT_POLICY_DECISION_TYPE_RESPONSE) {
		/* Files the window cannot show are saved to the downloads folder. */
		if (webkit_response_policy_decision_is_mime_type_supported(WEBKIT_RESPONSE_POLICY_DECISION(decision)))
			return FALSE;
		webkit_policy_decision_download(decision);
		return TRUE;
	}

	WebKitNavigationAction *action = webkit_navigation_policy_decision_get_navigation_action(
		WEBKIT_NAVIGATION_POLICY_DECISION(decision));
	const char *uri = webkit_uri_request_get_uri(webkit_navigation_action_get_request(action));

	/* about: covers about:blank and about:srcdoc, used by sandboxed frames. */
	if (type == WEBKIT_POLICY_DECISION_TYPE_NAVIGATION_ACTION &&
	    (is_app_uri(uri) || g_str_has_prefix(uri, "about:"))) {
		webkit_policy_decision_use(decision);
		return TRUE;
	}

	/* Only a click opens the browser; a page cannot do it by itself. Our own
	 * pages are never handed over, since their address may hold a token. */
	if (!is_app_uri(uri) && is_external_uri(uri) && webkit_navigation_action_is_user_gesture(action))
		open_external(uri);
	webkit_policy_decision_ignore(decision);
	return TRUE;
}

static void on_load_changed(WebKitWebView *view, WebKitLoadEvent event, gpointer data) {
	fix_signal_handlers();
}

static void on_web_process_terminated(WebKitWebView *view, WebKitWebProcessTerminationReason reason,
                                      gpointer url) {
	if (++crashes <= MAX_CRASH_RELOADS) {
		g_warning("web process ended (reason %d), reloading", reason);
		webkit_web_view_load_uri(view, url);
		return;
	}
	result = WW_PAGE_CRASHED;
	gtk_widget_destroy(window);
}

static void on_destroy(GtkWidget *widget, gpointer data) {
	window = NULL;
	gtk_main_quit();
}

static gboolean close_idle(gpointer data) {
	if (window)
		gtk_widget_destroy(window);
	return G_SOURCE_REMOVE;
}

void ww_close(void) { g_idle_add(close_idle, NULL); }

int ww_run(const char *app, const char *url, const char *origin, const char *title) {
	g_set_prgname(app);
	if (!gtk_init_check(NULL, NULL))
		return WW_NO_DISPLAY;

	app_origin = origin;
	result = WW_OK;
	crashes = 0;

	window = gtk_window_new(GTK_WINDOW_TOPLEVEL);
	gtk_window_set_title(GTK_WINDOW(window), title);
	gtk_window_set_default_size(GTK_WINDOW(window), 1280, 800);
	g_signal_connect(window, "destroy", G_CALLBACK(on_destroy), NULL);

	GtkWidget *view = webkit_web_view_new();
	GdkRGBA background = {0x11 / 255.0, 0x13 / 255.0, 0x18 / 255.0, 1};
	webkit_web_view_set_background_color(WEBKIT_WEB_VIEW(view), &background);
	webkit_settings_set_hardware_acceleration_policy(
		webkit_web_view_get_settings(WEBKIT_WEB_VIEW(view)),
		use_gpu() ? WEBKIT_HARDWARE_ACCELERATION_POLICY_ALWAYS : WEBKIT_HARDWARE_ACCELERATION_POLICY_NEVER);
	g_signal_connect(view, "decide-policy", G_CALLBACK(on_decide_policy), NULL);
	g_signal_connect(view, "load-changed", G_CALLBACK(on_load_changed), NULL);
	g_signal_connect(view, "web-process-terminated", G_CALLBACK(on_web_process_terminated), (gpointer)url);

	gtk_container_add(GTK_CONTAINER(window), view);
	webkit_web_view_load_uri(WEBKIT_WEB_VIEW(view), url);
	gtk_widget_show_all(window);
	fix_signal_handlers();
	gtk_main();
	return result;
}
