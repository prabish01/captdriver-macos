// LBP2900 Setup shares a USB Canon LBP2900 with phones and computers on the
// same network. It contains its own driver; Canon's driver is not needed.
//
// Licensed under the GNU General Public License Version 3, see ../COPYING.
package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"strings"
)

func hostname() string {
	h, _ := os.Hostname()
	h, _, _ = strings.Cut(h, ".")
	return h
}

// runFake serves a pretend printer that writes what it is sent to a file.
func runFake(path string, port int) {
	f, err := os.Create(path)
	if err != nil {
		log.Fatal(err)
	}
	fl := &fakeLink{sheets: -1, rec: f}
	s := newServer(hostname(), port, os.TempDir(), func() (link, error) { return fl, nil }, func() bool { return true })
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := s.run(ctx); err != nil {
		log.Fatal(err)
	}
}

func main() {
	fake := flag.String("fake", "", "pretend to be a printer and write the data to this `file`")
	port := flag.Int("port", 631, "network port, for -fake")
	platform := platformFlags()
	flag.Parse()
	if runService(*fake) {
		return
	}
	if *fake != "" {
		runFake(*fake, *port)
		return
	}
	platform()
}
