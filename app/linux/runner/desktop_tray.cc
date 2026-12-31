#include "desktop_tray.h"

#include <libayatana-appindicator/app-indicator.h>

#include <cstring>

namespace {
constexpr const char* modes[] = {"local_proxy", "system_proxy", "tun", "selected_apps"};
constexpr const char* labels[] = {"Local Proxy", "System proxy", "System VPN", "Selected apps"};

struct Tray {
  GtkWindow* window;
  FlMethodChannel* channel;
  AppIndicator* indicator;
  GtkWidget* open;
  GtkWidget* status;
  GtkWidget* choices[4];
  bool syncing = false;
  bool hide_on_close = true;
  bool quitting = false;
  bool startup;
  bool connected = false;

  ~Tray() {
    fl_method_channel_set_method_call_handler(channel, nullptr, nullptr, nullptr);
    g_object_unref(channel);
    g_object_unref(indicator);
  }
};

void notify(Tray* tray, const char* method, FlValue* value) {
  g_autoptr(FlValue) args = value;
  fl_method_channel_invoke_method(tray->channel, method, args, nullptr, nullptr,
                                  nullptr);
}

void show(Tray* tray) {
  gtk_window_present(tray->window);
  notify(tray, "onWindowVisibilityChanged", fl_value_new_bool(true));
}

void quit(Tray* tray) {
  if (tray->quitting) return;
  tray->quitting = true;
  fl_method_channel_invoke_method(
      tray->channel, "onQuitRequested", nullptr, nullptr,
      [](GObject* source, GAsyncResult* result, gpointer data) {
        g_autoptr(FlMethodResponse) response =
            fl_method_channel_invoke_method_finish(FL_METHOD_CHANNEL(source),
                                                    result, nullptr);
        if (!response || !FL_IS_METHOD_SUCCESS_RESPONSE(response)) {
          g_warning("Flutter did not confirm tray shutdown");
        }
        auto* window = GTK_WIDGET(data);
        gtk_widget_destroy(window);
        g_object_unref(window);
      },
      g_object_ref(tray->window));
}

gboolean close_window(GtkWidget*, GdkEvent*, Tray* tray) {
  if (tray->hide_on_close && tray->connected) {
    app_indicator_set_status(tray->indicator, APP_INDICATOR_STATUS_ACTIVE);
    gtk_widget_hide(GTK_WIDGET(tray->window));
    notify(tray, "onWindowVisibilityChanged", fl_value_new_bool(false));
  } else {
    quit(tray);
  }
  return TRUE;
}

void handle_call(FlMethodChannel*, FlMethodCall* call, gpointer data) {
  auto* tray = static_cast<Tray*>(data);
  const char* method = fl_method_call_get_name(call);
  FlValue* args = fl_method_call_get_args(call);
  auto str = [args](const char* key) {
    return fl_value_get_string(fl_value_lookup_string(args, key));
  };
  if (g_str_equal(method, "appIcon")) {
    // Either an icon's name or file from the app's menu entry, or its program.
    const int size = 96;
    const gchar* place = fl_value_get_string(args);
    g_autofree gchar* name = g_path_get_basename(place);
    auto* theme = gtk_icon_theme_get_default();
    g_autoptr(GdkPixbuf) icon = nullptr;
    if (g_path_is_absolute(place) && gdk_pixbuf_get_file_info(place, nullptr, nullptr)) {
      icon = gdk_pixbuf_new_from_file_at_size(place, size, size, nullptr);
    }
    if (!icon) {
      icon = gtk_icon_theme_load_icon(theme, name, size, GTK_ICON_LOOKUP_FORCE_SIZE, nullptr);
    }
    if (!icon) {
      // Some entries name a file, such as "app.png", that is in the theme as "app".
      if (gchar* dot = strrchr(name, '.')) {
        if (g_str_equal(dot, ".png") || g_str_equal(dot, ".svg") || g_str_equal(dot, ".xpm")) {
          *dot = '\0';
          icon = gtk_icon_theme_load_icon(theme, name, size, GTK_ICON_LOOKUP_FORCE_SIZE, nullptr);
        }
      }
    }
    if (!icon) {
      GList* apps = g_app_info_get_all();
      for (auto* it = apps; it && !icon; it = it->next) {
        auto* app = G_APP_INFO(it->data);
        auto* exe = g_app_info_get_executable(app);
        if (!exe || !g_app_info_get_icon(app)) continue;
        g_autofree gchar* base = g_path_get_basename(exe);
        if (!g_str_equal(base, name)) continue;
        g_autoptr(GtkIconInfo) info = gtk_icon_theme_lookup_by_gicon(
            theme, g_app_info_get_icon(app), size, GTK_ICON_LOOKUP_FORCE_SIZE);
        if (info) icon = gtk_icon_info_load_icon(info, nullptr);
      }
      g_list_free_full(apps, g_object_unref);
    }
    if (!icon) {
      icon = gtk_icon_theme_load_icon(theme, "application-x-executable", size,
                                      GTK_ICON_LOOKUP_FORCE_SIZE, nullptr);
    }
    g_autofree gchar* buffer = nullptr;
    gsize length = 0;
    if (icon && gdk_pixbuf_save_to_buffer(icon, &buffer, &length, "png", nullptr, nullptr)) {
      g_autoptr(FlValue) bytes = fl_value_new_uint8_list(
          reinterpret_cast<const uint8_t*>(buffer), length);
      fl_method_call_respond_success(call, bytes, nullptr);
      return;
    }
  } else if (g_str_equal(method, "syncState")) {
    tray->hide_on_close = !g_str_equal(str("closeBehavior"), "exit_app");
    bool busy = fl_value_get_bool(fl_value_lookup_string(args, "busyConnecting"));
    tray->syncing = true;
    for (int i = 0; i < 4; ++i) {
      gtk_widget_set_sensitive(tray->choices[i], !busy);
      if (g_str_equal(str("tunnelMode"), modes[i])) {
        gtk_check_menu_item_set_active(GTK_CHECK_MENU_ITEM(tray->choices[i]), TRUE);
      }
    }
    tray->syncing = false;
    bool dev = fl_value_get_bool(fl_value_lookup_string(args, "isDev"));
    gtk_menu_item_set_label(GTK_MENU_ITEM(tray->open), dev ? "Open chori DEV" : "Open chori");
    g_autofree char* icon = g_strdup_printf("chori-%s", str("badge"));
    app_indicator_set_icon_full(tray->indicator, icon, "chori");
    // Logging out hides the icon.
    app_indicator_set_status(tray->indicator, APP_INDICATOR_STATUS_ACTIVE);
  } else if (g_str_equal(method, "setHoverText")) {
    gtk_menu_item_set_label(GTK_MENU_ITEM(tray->status), str("tooltip"));
    app_indicator_set_title(tray->indicator, str("title"));
  } else if (g_str_equal(method, "removeTrayIcon")) {
    app_indicator_set_status(tray->indicator, APP_INDICATOR_STATUS_PASSIVE);
  }
  fl_method_call_respond_success(call, nullptr, nullptr);
}
}  // namespace

void show_desktop_window(GtkWindow* window) {
  show(static_cast<Tray*>(g_object_get_data(G_OBJECT(window), "tray")));
}

void setup_desktop_tray(GtkWindow* window, FlView* view, bool startup) {
  auto* tray = new Tray{};
  tray->window = window;
  tray->startup = startup;
  g_object_set_data_full(G_OBJECT(window), "tray", tray,
                         [](gpointer data) { delete static_cast<Tray*>(data); });
  g_autoptr(FlStandardMethodCodec) codec = fl_standard_method_codec_new();
  tray->channel = fl_method_channel_new(
      fl_engine_get_binary_messenger(fl_view_get_engine(view)),
      "dev.choriconnect/desktop_tray", FL_METHOD_CODEC(codec));
  fl_method_channel_set_method_call_handler(tray->channel, handle_call, tray, nullptr);

  g_autofree char* exe = g_file_read_link("/proc/self/exe", nullptr);
  g_autofree char* dir = g_path_get_dirname(exe);
  g_autofree char* icons = g_build_filename(dir, "data", "tray", nullptr);
  tray->indicator = app_indicator_new_with_path(
      "chori", "chori-off", APP_INDICATOR_CATEGORY_APPLICATION_STATUS, icons);
  GtkWidget* menu = gtk_menu_new();
  auto add = [menu](const char* label) {
    auto* item = label ? gtk_menu_item_new_with_label(label) : gtk_separator_menu_item_new();
    gtk_menu_shell_append(GTK_MENU_SHELL(menu), item);
    return item;
  };
  tray->open = add("Open chori");
  g_signal_connect_swapped(tray->open, "activate", G_CALLBACK(show), tray);
  auto* reset = add("Reset Window Position");
  g_signal_connect_swapped(reset, "activate", G_CALLBACK(+[](Tray* t) {
    gtk_window_unmaximize(t->window);
    gtk_window_resize(t->window, 420, 720);
    gtk_window_set_position(t->window, GTK_WIN_POS_CENTER);
    show(t);
  }), tray);
  add(nullptr);
  tray->status = add("chori");
  gtk_widget_set_sensitive(tray->status, FALSE);
  auto* submenu = gtk_menu_new();
  gtk_menu_item_set_submenu(GTK_MENU_ITEM(add("Mode")), submenu);
  GSList* group = nullptr;
  for (int i = 0; i < 4; ++i) {
    auto* item = gtk_radio_menu_item_new_with_label(group, labels[i]);
    tray->choices[i] = item;
    group = gtk_radio_menu_item_get_group(GTK_RADIO_MENU_ITEM(item));
    gtk_menu_shell_append(GTK_MENU_SHELL(submenu), item);
    g_signal_connect(item, "activate", G_CALLBACK(+[](GtkCheckMenuItem* choice, Tray* t) {
      if (t->syncing || !gtk_check_menu_item_get_active(choice)) return;
      for (int j = 0; j < 4; ++j) {
        if (t->choices[j] == GTK_WIDGET(choice)) {
          notify(t, "onTunnelModeSelected", fl_value_new_string(modes[j]));
        }
      }
    }), tray);
  }
  add(nullptr);
  g_signal_connect_swapped(add("Quit"), "activate", G_CALLBACK(quit), tray);
  gtk_widget_show_all(menu);
  app_indicator_set_menu(tray->indicator, GTK_MENU(menu));
  app_indicator_set_secondary_activate_target(tray->indicator, tray->open);
  g_signal_connect(window, "delete-event", G_CALLBACK(close_window), tray);
  g_signal_connect(tray->indicator, "connection-changed",
      G_CALLBACK(+[](AppIndicator*, gboolean connected, Tray* t) {
        t->connected = connected;
        if (t->quitting) return;
        if (connected && t->startup) {
          g_object_set_data(G_OBJECT(t->window), "start-hidden", GINT_TO_POINTER(1));
          gtk_widget_hide(GTK_WIDGET(t->window));
          notify(t, "onWindowVisibilityChanged", fl_value_new_bool(false));
        } else if (!connected) {
          show(t);
        }
        t->startup = false;
      }), tray);
  app_indicator_set_status(tray->indicator, APP_INDICATOR_STATUS_ACTIVE);
}
