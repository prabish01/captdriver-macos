#pragma once

#include "std.h"

#define SCREEN_LEVELS 6

/*
 * Redraw the photo areas of a 1-bit page with a regular dot pattern.
 *
 * CUPS on macOS renders greys as error-diffused (random looking) dots, which
 * Hi-SCoA can hardly compress. A full-page photo then needs more memory than
 * the printer has. Regular dots compress several times better. Text and line
 * art are left alone. Higher levels (1..SCREEN_LEVELS) are coarser and smaller.
 */
void screen_page(uint8_t *dst, const uint8_t *src, unsigned line_size,
		unsigned num_lines, unsigned level);
