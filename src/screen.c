/*
 * Licensed under the GNU General Public License Version 3
 *
 * This program is free software; you can redistribute it and/or modify
 * it under the terms of the GNU General Public License as published by
 * the Free Software Foundation; either version 3 of the License, or
 * (at your option) any later version.
 */

#include "screen.h"

#include "std.h"

#include <stdlib.h>
#include <string.h>

/* 45 degree clustered dots, two per 8x8 cell (106 lpi at 600 dpi) */
static const uint8_t dots[8][8] = {
	{ 4, 16, 48, 57, 58, 54, 22, 6 },
	{ 18, 28, 33, 43, 45, 34, 30, 20 },
	{ 50, 32, 25, 11, 13, 27, 35, 52 },
	{ 56, 41, 9, 1, 3, 15, 47, 59 },
	{ 63, 55, 23, 7, 5, 17, 49, 60 },
	{ 44, 39, 31, 21, 19, 29, 36, 42 },
	{ 12, 26, 38, 53, 51, 37, 24, 10 },
	{ 2, 14, 46, 62, 61, 40, 8, 0 },
};

struct cell {
	uint8_t black;  /* black pixels, 0..64 */
	uint8_t edges;  /* black/white changes, both directions */
};

/* cells averaged together (across, down) and tone steps for each level */
static const struct { uint8_t w, h, step; } levels[SCREEN_LEVELS + 1] = {
	{ 1, 1, 1 }, { 1, 1, 2 }, { 1, 1, 4 }, { 2, 1, 4 }, { 2, 2, 4 }, { 4, 2, 4 }, { 8, 4, 8 },
};

static unsigned popcount8(unsigned v)
{
	unsigned n = 0;
	for (; v; v &= v - 1)
		++n;
	return n;
}

/* Many scattered dots around this cell? Text and lines have few edges per pixel. */
static bool is_photo(const struct cell *cells, unsigned cw, unsigned ch, unsigned x, unsigned y)
{
	unsigned black = 0, edges = 0, total = 0;
	unsigned x0 = x ? x - 1 : 0, x1 = x + 1 < cw ? x + 1 : x;
	unsigned y0 = y ? y - 1 : 0, y1 = y + 1 < ch ? y + 1 : y;
	unsigned i, j;
	for (j = y0; j <= y1; ++j) {
		for (i = x0; i <= x1; ++i) {
			black += cells[j * cw + i].black;
			edges += cells[j * cw + i].edges;
			total += 64;
		}
	}
	if (black > total - black)
		black = total - black;
	return black && edges * 2 >= black * 3;
}

void screen_page(uint8_t *dst, const uint8_t *src, unsigned line_size,
		unsigned num_lines, unsigned level)
{
	const unsigned cw = line_size, ch = num_lines / 8;
	const unsigned gw = levels[level].w, gh = levels[level].h, step = levels[level].step;
	struct cell *cells = calloc((size_t) cw * ch + 1, sizeof(struct cell));
	unsigned x, y, i, j, r, b;

	if (! cells)
		abort();
	memcpy(dst, src, (size_t) line_size * num_lines);

	for (y = 0; y < ch; ++y) {
		for (x = 0; x < cw; ++x) {
			struct cell *c = &cells[y * cw + x];
			unsigned prev = 0;
			for (r = 0; r < 8; ++r) {
				unsigned v = src[(size_t) (y * 8 + r) * line_size + x];
				c->black += popcount8(v);
				c->edges += popcount8((v ^ (v >> 1)) & 0x7F);
				if (r)
					c->edges += popcount8(v ^ prev);
				prev = v;
			}
		}
	}

	for (y = 0; y < ch; y += gh) {
		for (x = 0; x < cw; x += gw) {
			unsigned sum = 0, n = 0, tone;
			for (j = y; j < y + gh && j < ch; ++j)
				for (i = x; i < x + gw && i < cw; ++i)
					if (is_photo(cells, cw, ch, i, j)) {
						sum += cells[j * cw + i].black;
						++n;
					}
			if (! n)
				continue;
			tone = (sum + n * step / 2) / (n * step) * step;
			for (j = y; j < y + gh && j < ch; ++j)
				for (i = x; i < x + gw && i < cw; ++i) {
					if (! is_photo(cells, cw, ch, i, j))
						continue;
					for (r = 0; r < 8; ++r) {
						unsigned v = 0;
						for (b = 0; b < 8; ++b)
							v = (v << 1) | (dots[r][b] < tone);
						dst[(size_t) (j * 8 + r) * line_size + i] = v;
					}
				}
		}
	}
	free(cells);
}
