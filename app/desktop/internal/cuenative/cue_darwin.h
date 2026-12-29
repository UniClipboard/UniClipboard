#pragma once
#include <stdbool.h>
#include <stdint.h>
#include <stdlib.h>

typedef struct { double x, y, width, scale, height; bool dark; } CuePlacement;
CuePlacement cue_placement(double width, double h, int side);
uintptr_t cue_panel(CuePlacement placement);
bool cue_present(uintptr_t panel, CuePlacement placement, bool changed, bool countdown);
void cue_close(uintptr_t panel);
void cue_invalidate(uintptr_t panel);
void cue_progress(uintptr_t panel, double opacity);

void cue_box(uintptr_t context, double x, double y, double w, double h, double r, double stroke, uint32_t color);
void cue_line(uintptr_t context, double x, double y, double x2, double y2, uint32_t color);
void cue_arc(uintptr_t context, double x, double y, double r, double fraction, uint32_t color);
void cue_label(uintptr_t ref, const void *text, size_t length, double x, double y, double width, double size, uint32_t color, bool center);

uintptr_t cue_pixels(double width, double scale);
uintptr_t cue_snapshot(uintptr_t bitmap);
void cue_blit(uintptr_t target, uintptr_t image, double width);
void cue_drop(uintptr_t image);
