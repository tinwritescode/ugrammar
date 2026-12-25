// What the app needs from AppKit that Wails has no API for. Everything but ug_notify runs on the main thread.
// Rects are in points from the top left of the main display, y down.
#ifndef UG_NATIVE_H
#define UG_NATIVE_H

#include <stdbool.h>

typedef struct { double x, y, w, h; } ug_rect;
typedef struct { ug_rect bounds, work; } ug_screen;

// Makes the popover a window that is clicked without ever taking the keyboard.
void ug_never_key(void *window);
void ug_place(void *window, ug_rect r);
void ug_show(void *window, bool focus);
void ug_hide(void *window);
bool ug_visible(void *window);

int ug_screens(ug_screen *out, int max);
ug_rect ug_cursor(void);

// Menus are JSON arrays of app.MenuItem.
void ug_status_set(const char *title, const char *tooltip, const char *menu);
bool ug_status_rect(ug_rect *out);
// Opens a menu at the mouse. True when an item was picked; ugPopupPicked then gets its id.
bool ug_popup_menu(const char *menu);

bool ug_ask(const char *title, const char *body, const char *ok, const char *cancel, bool warning);
// The caller frees the path; NULL for none.
char *ug_pick_app(void);
void ug_drag_file(void *window, const char *path);
void ug_hide_app(void);
void ug_set_dark(bool dark);

// False when macOS will not show it: no permission (yet), or not in an app bundle.
bool ug_notify(const char *title, const char *body);

#endif
