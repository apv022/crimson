#ifndef CRIMSON_WINDOW_H
#define CRIMSON_WINDOW_H

enum { WW_OK = 0, WW_NO_DISPLAY = 1, WW_PAGE_CRASHED = 2 };

/* Opens the window and runs the GTK main loop until it is closed. */
int ww_run(const char *app, const char *url, const char *origin, const char *title);

/* Closes the window from any thread. */
void ww_close(void);

#endif
