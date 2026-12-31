/*
 * CUPS filter for macOS: print Apple raster (image/urf), the format iPhones send.
 *
 * macOS lists image/urf as supported but none of its filters can read it.
 * This runs:  URF -> PDF (here) | cgpdftoraster (macOS) | rastertocapt
 *
 * Licensed under the GNU General Public License Version 3
 *
 * This program is free software; you can redistribute it and/or modify
 * it under the terms of the GNU General Public License as published by
 * the Free Software Foundation; either version 3 of the License, or
 * (at your option) any later version.
 */

#include "std.h"

#include <fcntl.h>
#include <signal.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>
#include <zlib.h>

#define MAX_PAGES 2000
#define MAX_DIM 30000

#ifndef PDFTORASTER
#define PDFTORASTER "/usr/libexec/cups/filter/cgpdftoraster"
#endif

static long out_pos;
static long offsets[3 + 4 * MAX_PAGES];

static void die(const char *msg)
{
	fprintf(stderr, "ERROR: urftocapt: %s\n", msg);
	exit(1);
}

static void put(FILE *out, const void *buf, size_t size)
{
	if (fwrite(buf, 1, size, out) != size)
		die("cannot write PDF");
	out_pos += size;
}

static void put_str(FILE *out, const char *s)
{
	put(out, s, strlen(s));
}

static void begin_obj(FILE *out, unsigned num)
{
	char buf[32];
	offsets[num] = out_pos;
	snprintf(buf, sizeof(buf), "%u 0 obj\n", num);
	put_str(out, buf);
}

static uint32_t be32(const uint8_t *p)
{
	return ((uint32_t) p[0] << 24) | (p[1] << 16) | (p[2] << 8) | p[3];
}

static void need(FILE *in, void *buf, size_t size)
{
	if (fread(buf, 1, size, in) != size)
		die("page data ends too early");
}

static uint8_t to_gray(const uint8_t *px, unsigned bytes)
{
	return bytes == 1 ? px[0] : (299 * px[0] + 587 * px[1] + 114 * px[2] + 500) / 1000;
}

/* One line of PackBits-like data: 0x80 = rest is white, <0x80 = repeat, >0x80 = literal */
static void read_line(FILE *in, uint8_t *line, unsigned width, unsigned bytes)
{
	unsigned x = 0;
	uint8_t px[3];
	while (x < width) {
		uint8_t code;
		unsigned count;
		need(in, &code, 1);
		if (code == 0x80) {
			memset(line + x, 0xFF, width - x);
			return;
		}
		count = code < 0x80 ? code + 1u : 257u - code;
		if (count > width - x)
			die("bad line in page data");
		if (code < 0x80) {
			need(in, px, bytes);
			memset(line + x, to_gray(px, bytes), count);
			x += count;
		} else {
			while (count--) {
				need(in, px, bytes);
				line[x++] = to_gray(px, bytes);
			}
		}
	}
}

static void deflate_line(FILE *out, z_stream *z, const uint8_t *line, unsigned width, int flush)
{
	uint8_t buf[16384];
	z->next_in = (Bytef *) line;
	z->avail_in = width;
	do {
		z->next_out = buf;
		z->avail_out = sizeof(buf);
		if (deflate(z, flush) == Z_STREAM_ERROR)
			die("compression failed");
		put(out, buf, sizeof(buf) - z->avail_out);
	} while (z->avail_out == 0);
}

static void urf_to_pdf(FILE *in, FILE *out)
{
	uint8_t head[32];
	char buf[512];
	unsigned pages = 0;
	unsigned i, nobj;
	long xref;

	need(in, head, 12);
	if (memcmp(head, "UNIRAST", 8))
		die("not an Apple raster file");
	put_str(out, "%PDF-1.4\n");

	while (fread(head, 1, sizeof(head), in) == sizeof(head)) {
		unsigned bytes = head[0] / 8;
		unsigned width = be32(head + 12), height = be32(head + 16), dpi = be32(head + 20);
		unsigned obj = 3 + 4 * pages;
		unsigned y = 0;
		long start;
		uint8_t *line;
		z_stream z;

		fprintf(stderr, "DEBUG: urftocapt: page %u: %ux%u, %u bpp, %u dpi\n",
				pages + 1, width, height, head[0], dpi);
		if (head[0] != 8 && head[0] != 24)
			die("unsupported colour depth");
		if (! width || ! height || width > MAX_DIM || height > MAX_DIM || dpi < 72 || dpi > 2400)
			die("unsupported page size");
		if (pages == MAX_PAGES)
			die("too many pages");

		begin_obj(out, obj);
		snprintf(buf, sizeof(buf), "<</Type/Page/Parent 2 0 R/MediaBox[0 0 %.3f %.3f]"
			"/Resources<</XObject<</I %u 0 R>>>>/Contents %u 0 R>>\nendobj\n",
			width * 72.0 / dpi, height * 72.0 / dpi, obj + 2, obj + 1);
		put_str(out, buf);

		begin_obj(out, obj + 1);
		snprintf(buf, sizeof(buf), "%.3f 0 0 %.3f 0 0 cm /I Do",
			width * 72.0 / dpi, height * 72.0 / dpi);
		{
			char full[600];
			snprintf(full, sizeof(full), "<</Length %u>>stream\n%s\nendstream\nendobj\n",
				(unsigned) strlen(buf), buf);
			put_str(out, full);
		}

		begin_obj(out, obj + 2);
		snprintf(buf, sizeof(buf), "<</Type/XObject/Subtype/Image/Width %u/Height %u"
			"/ColorSpace/DeviceGray/BitsPerComponent 8/Filter/FlateDecode/Length %u 0 R>>stream\n",
			width, height, obj + 3);
		put_str(out, buf);
		start = out_pos;

		line = malloc(width);
		memset(&z, 0, sizeof(z));
		if (! line || deflateInit(&z, 1) != Z_OK)
			die("out of memory");
		while (y < height) {
			uint8_t repeat;
			unsigned n;
			need(in, &repeat, 1);
			n = repeat + 1u;
			if (n > height - y)
				n = height - y;
			read_line(in, line, width, bytes);
			for (y += n; n; --n)
				deflate_line(out, &z, line, width, Z_NO_FLUSH);
		}
		deflate_line(out, &z, line, 0, Z_FINISH);
		deflateEnd(&z);
		free(line);

		snprintf(buf, sizeof(buf), "%ld\nendobj\n", out_pos - start);
		put_str(out, "\nendstream\nendobj\n");
		begin_obj(out, obj + 3);
		put_str(out, buf);
		++pages;
	}
	if (! pages)
		die("no pages in job");

	begin_obj(out, 1);
	put_str(out, "<</Type/Catalog/Pages 2 0 R>>\nendobj\n");
	begin_obj(out, 2);
	put_str(out, "<</Type/Pages/Kids[");
	for (i = 0; i < pages; ++i) {
		snprintf(buf, sizeof(buf), "%u 0 R ", 3 + 4 * i);
		put_str(out, buf);
	}
	snprintf(buf, sizeof(buf), "]/Count %u>>\nendobj\n", pages);
	put_str(out, buf);

	nobj = 3 + 4 * pages;
	xref = out_pos;
	snprintf(buf, sizeof(buf), "xref\n0 %u\n0000000000 65535 f \n", nobj);
	put_str(out, buf);
	for (i = 1; i < nobj; ++i) {
		snprintf(buf, sizeof(buf), "%010ld 00000 n \n", offsets[i]);
		put_str(out, buf);
	}
	snprintf(buf, sizeof(buf), "trailer<</Size %u/Root 1 0 R>>\nstartxref\n%ld\n%%%%EOF\n", nobj, xref);
	put_str(out, buf);
	if (fflush(out))
		die("cannot write PDF");
}

/* Fork; the child gets stdout on a pipe, the parent reads that pipe as stdin. */
static bool start_stage(void)
{
	int fds[2];
	pid_t pid = -1;
	if (pipe(fds) || (pid = fork()) < 0)
		die("cannot start conversion");
	dup2(fds[pid ? 0 : 1], pid ? 0 : 1);
	close(fds[0]);
	close(fds[1]);
	if (! pid) {
		/* back and side channels belong to the driver only */
		close(3);
		close(4);
	}
	return ! pid;
}

int main(int argc, char *argv[])
{
	char driver[1024];
	char *slash;

	if (argc == 2 && ! strcmp(argv[1], "--pdf")) {
		urf_to_pdf(stdin, stdout);
		return 0;
	}
	if (argc < 6 || argc > 7) {
		fprintf(stderr, "Usage: %s job-id user title copies options [file]\n", argv[0]);
		return 1;
	}
	if (argc == 7) {
		int fd = open(argv[6], O_RDONLY);
		if (fd < 0)
			die("cannot open print file");
		dup2(fd, 0);
		close(fd);
		argv[6] = NULL;
	}

	/* rastertocapt sits next to this program; CUPS passes a full path or just the name */
	snprintf(driver, sizeof(driver), "%s", strchr(argv[0], '/') ? argv[0] : DRIVER_DIR "/x");
	slash = strrchr(driver, '/');
	snprintf(slash, sizeof(driver) - (slash - driver), "/rastertocapt");

	if (start_stage()) {
		urf_to_pdf(stdin, stdout);
		return 0;
	}
	setenv("CONTENT_TYPE", "application/pdf", 1);
	setenv("FINAL_CONTENT_TYPE", "application/vnd.cups-raster", 1);
	if (start_stage()) {
		execv(PDFTORASTER, argv);
		die("cannot run cgpdftoraster");
	}
	/* The driver keeps this process id, so cancelling the job still reaches it. */
	execv(driver, argv);
	die("cannot run rastertocapt");
	return 1;
}
