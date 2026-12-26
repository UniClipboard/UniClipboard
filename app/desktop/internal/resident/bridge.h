#include <stdbool.h>
#include <stddef.h>
#include <stdint.h>

int unic_run(void);
bool unic_main_thread(void);
void unic_signal(void);
void unic_stop(void);
bool unic_tray_create(const char *name);
void unic_tray_destroy(void);
bool unic_tray_image(const void *bytes, size_t length, bool template);
void unic_tray_tooltip(const char *title);
void unic_menu_begin(void);
void unic_menu_add(const char *title, int action);
void unic_menu_popup(void);
char *unic_languages(void);
void unic_badge(int count);
int unic_hotkey_register(unsigned int key, unsigned int modifiers, unsigned int id, uintptr_t *handle);
void unic_hotkey_unregister(uintptr_t handle);
bool unic_login_enabled(void);
bool unic_login_set(bool enabled);
bool unic_notifications_ready(void);
void unic_notify(const char *id, const char *title, const char *subtitle, const char *body,
                      const char *group, bool silent, unsigned long sequence);
void unic_set_appearance(const char *mode);
void unic_play_chime(const void *bytes, size_t length);
