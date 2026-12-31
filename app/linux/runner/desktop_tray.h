#pragma once
#include <flutter_linux/flutter_linux.h>
#include <gtk/gtk.h>

void setup_desktop_tray(GtkWindow* window, FlView* view, bool startup);
void show_desktop_window(GtkWindow* window);
