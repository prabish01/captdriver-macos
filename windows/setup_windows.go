package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

const (
	svcName  = "LBP2900Share"
	appTitle = "LBP2900 Printer Setup (unofficial)"
	uninst   = `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\` + svcName
)

func programDir() string { return filepath.Join(os.Getenv("ProgramFiles"), "LBP2900 Share") }
func dataDir() string    { return filepath.Join(os.Getenv("ProgramData"), "LBP2900 Share") }

type service struct{ fake string }

func (sv service) Execute(_ []string, req <-chan svc.ChangeRequest, st chan<- svc.Status) (bool, uint32) {
	st <- svc.Status{State: svc.StartPending}
	dir := dataDir()
	if fi, err := os.Stat(filepath.Join(dir, "log.txt")); err == nil && fi.Size() > 5<<20 {
		os.Rename(filepath.Join(dir, "log.txt"), filepath.Join(dir, "log.old.txt"))
	}
	if f, err := os.OpenFile(filepath.Join(dir, "log.txt"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
		log.SetOutput(f)
		defer f.Close()
	}
	jobs := filepath.Join(dir, "jobs")
	os.RemoveAll(jobs) // documents left by a crash
	os.MkdirAll(jobs, 0o700)

	open, present := openUSB, usbPresent
	if sv.fake != "" {
		f, err := os.Create(sv.fake)
		if err != nil {
			log.Print(err)
			return true, 1
		}
		fl := &fakeLink{sheets: -1, rec: f}
		open, present = func() (link, error) { return fl, nil }, func() bool { return true }
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- newServer(hostname(), 631, jobs, open, present).run(ctx) }()
	st <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	for {
		select {
		case err := <-done:
			log.Printf("stopped: %v", err)
			return true, 2
		case c := <-req:
			switch c.Cmd {
			case svc.Interrogate:
				st <- c.CurrentStatus
			case svc.Stop, svc.Shutdown:
				st <- svc.Status{State: svc.StopPending}
				cancel()
				select {
				case <-done:
				case <-time.After(5 * time.Second):
				}
				return false, 0
			}
		}
	}
}

func box(text string, flags uint32) int32 {
	t, _ := windows.UTF16PtrFromString(text)
	c, _ := windows.UTF16PtrFromString(appTitle)
	r, _ := windows.MessageBox(0, t, c, flags|windows.MB_SETFOREGROUND)
	return r
}

func command(name string, args ...string) (string, error) {
	c := exec.Command(name, args...)
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := c.CombinedOutput()
	if err != nil {
		err = fmt.Errorf("%s: %w: %s", filepath.Base(name), err, strings.TrimSpace(string(out)))
	}
	return string(out), err
}

func system(name string) string { return filepath.Join(os.Getenv("SystemRoot"), "System32", name) }

func powershell(script string) (string, error) {
	return command(system(`WindowsPowerShell\v1.0\powershell.exe`), "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass",
		"-Command", "$ErrorActionPreference='Stop'; "+script)
}

func removeService() error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(svcName)
	if err != nil {
		return nil // not installed
	}
	s.Control(svc.Stop)
	for i := 0; i < 40; i++ {
		if q, err := s.Query(); err != nil || q.State == svc.Stopped {
			break
		}
		time.Sleep(250 * time.Millisecond)
	}
	err = s.Delete()
	s.Close()
	for i := 0; i < 40; i++ {
		s, e := m.OpenService(svcName)
		if e != nil {
			return nil
		}
		s.Close()
		time.Sleep(250 * time.Millisecond)
	}
	return err
}

func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := to + ".new"
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if _, err = io.Copy(out, in); err == nil {
		err = out.Close()
	} else {
		out.Close()
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp, to)
}

const firewallRule = "LBP2900 printer sharing"

func install(fake string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if err := removeService(); err != nil {
		return err
	}
	for _, d := range []string{programDir(), dataDir()} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	// print jobs and the log are private to the service and administrators
	if _, err := command(system("icacls.exe"), dataDir(), "/inheritance:r", "/grant:r",
		"*S-1-5-18:(OI)(CI)F", "*S-1-5-32-544:(OI)(CI)F"); err != nil {
		return err
	}
	exe := filepath.Join(programDir(), "LBP2900Share.exe")
	if !strings.EqualFold(self, exe) {
		if err := copyFile(self, exe); err != nil {
			return err
		}
	}

	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	args := []string{}
	if fake != "" {
		args = []string{"-fake", fake}
	}
	s, err := m.CreateService(svcName, exe, mgr.Config{DisplayName: "LBP2900 printer sharing", StartType: mgr.StartAutomatic,
		Description: "Lets phones and computers on this network print to the Canon LBP2900 connected to this PC."}, args...)
	if err != nil {
		return err
	}
	defer s.Close()
	s.SetRecoveryActions([]mgr.RecoveryAction{{Type: mgr.ServiceRestart, Delay: 5 * time.Second}}, 86400)

	// Only this program, only from the local network, not on networks marked Public.
	command(system("netsh.exe"), "advfirewall", "firewall", "delete", "rule", "name="+firewallRule)
	for _, r := range [][]string{{"protocol=TCP", "localport=631"}, {"protocol=UDP", "localport=5353"}} {
		a := append([]string{"advfirewall", "firewall", "add", "rule", "name=" + firewallRule, "dir=in", "action=allow",
			"program=" + exe, "remoteip=localsubnet", "profile=private,domain"}, r...)
		if _, err := command(system("netsh.exe"), a...); err != nil {
			return err
		}
	}
	if err := s.Start(); err != nil {
		return err
	}
	for i := 0; ; i++ {
		if r, err := http.Get("http://localhost:631/"); err == nil {
			r.Body.Close()
			break
		} else if i > 40 {
			return fmt.Errorf("the sharing service did not start: %w", err)
		}
		time.Sleep(250 * time.Millisecond)
	}

	k, _, err := registry.CreateKey(registry.LOCAL_MACHINE, uninst, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	k.SetStringValue("DisplayName", "LBP2900 Share")
	k.SetStringValue("DisplayVersion", version)
	k.SetStringValue("Publisher", "captdriver (open source)")
	k.SetStringValue("URLInfoAbout", "https://github.com/prabish01/captdriver-macos")
	k.SetStringValue("UninstallString", `"`+exe+`" -uninstall`)
	k.SetDWordValue("NoModify", 1)
	k.SetDWordValue("NoRepair", 1)
	return nil
}

// addPrinter adds the shared printer to this PC's own printer list.
func addPrinter() error {
	_, err := powershell(`if (-not (Get-Printer -Name '` + localPrinter + `' -ErrorAction SilentlyContinue)) { ` +
		`Add-Printer -Name '` + localPrinter + `' -IppURL 'http://localhost:631/ipp/print' }`)
	return err
}

// Not "Canon LBP2900": Canon's own driver uses that name.
const localPrinter = "Canon LBP2900 (shared)"

func publicNetwork() bool {
	out, err := powershell(`(Get-NetConnectionProfile).NetworkCategory`)
	return err == nil && strings.Contains(out, "Public")
}

func uninstall() error {
	powershell(`Remove-Printer -Name '` + localPrinter + `' -ErrorAction SilentlyContinue`)
	err := removeService()
	command(system("netsh.exe"), "advfirewall", "firewall", "delete", "rule", "name="+firewallRule)
	os.RemoveAll(dataDir())
	registry.DeleteKey(registry.LOCAL_MACHINE, uninst)
	exe := filepath.Join(programDir(), "LBP2900Share.exe")
	if os.Remove(exe) != nil { // running from there: Windows removes it at the next restart
		for _, f := range []string{exe, programDir()} {
			p, _ := windows.UTF16PtrFromString(f)
			windows.MoveFileEx(p, nil, windows.MOVEFILE_DELAY_UNTIL_REBOOT)
		}
	} else {
		os.Remove(programDir())
	}
	return err
}

func elevate(args string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	verb, _ := windows.UTF16PtrFromString("runas")
	file, _ := windows.UTF16PtrFromString(self)
	a, _ := windows.UTF16PtrFromString(args)
	return windows.ShellExecute(0, verb, file, a, nil, windows.SW_SHOWNORMAL)
}

func platformFlags() func() {
	doInstall := flag.Bool("install", false, "install without asking first")
	doRemove := flag.Bool("uninstall", false, "remove everything")
	silent := flag.Bool("silent", false, "no message boxes; exit code tells the result")
	svcFake := flag.String("install-fake", "", "with -install: use a pretend printer that writes to this `file`")

	return func() {
		fail := func(err error) {
			if *silent {
				fmt.Fprintln(os.Stderr, err)
				os.WriteFile(filepath.Join(os.TempDir(), "lbp2900-setup-error.txt"), []byte(err.Error()), 0o600)
			} else {
				box("Setup could not finish:\n\n"+err.Error(), windows.MB_ICONERROR)
			}
			os.Exit(1)
		}
		admin := windows.GetCurrentProcessToken().IsElevated()
		switch {
		case *doRemove:
			if !admin {
				if elevate("-uninstall") != nil {
					os.Exit(1)
				}
				return
			}
			if !*silent && box("Remove the LBP2900 printer and stop sharing it?", windows.MB_YESNO|windows.MB_ICONQUESTION) != 6 {
				return
			}
			if err := uninstall(); err != nil {
				fail(err)
			}
			if !*silent {
				box("The LBP2900 printer was removed.", windows.MB_ICONINFORMATION)
			}
		case *doInstall:
			if !admin {
				fail(fmt.Errorf("administrator rights are needed"))
			}
			if err := install(*svcFake); err != nil {
				fail(err)
			}
			err := addPrinter()
			if *silent {
				if err != nil {
					fail(err)
				}
				return
			}
			text := "The printer is set up. Plug in the LBP2900 with its USB cable and switch it on.\n\n" +
				"iPhone / iPad / Android: open Print and choose \"Canon LBP2900 @ " + hostname() + "\".\n" +
				"This PC: choose \"" + localPrinter + "\".\n\nThis PC must be on and awake for others to print."
			if err != nil {
				text += "\n\nWindows could not add the printer to this PC's own list. Phones can still use it.\n(" + err.Error() + ")"
			}
			if publicNetwork() {
				text += "\n\nIMPORTANT: Windows treats your current network as Public, so phones cannot reach this PC. " +
					"If you trust this network, open Settings > Network & internet > Properties and choose Private."
			}
			box(text, windows.MB_ICONINFORMATION)
		default:
			if box("This sets up a Canon LBP2900 / LBP3000 USB printer on this PC and shares it with phones and computers on the same network.\n\n"+
				"Anyone on your network will be able to print to it.\n\nFree, open source and unofficial. Not made or endorsed by Canon Inc.\n\nContinue?",
				windows.MB_OKCANCEL|windows.MB_ICONINFORMATION) != 1 {
				return
			}
			if err := elevate("-install"); err != nil {
				box("Setup needs administrator permission. Nothing was changed.", windows.MB_ICONWARNING)
			}
		}
	}
}

// runService is true when Windows started this program as a service.
func runService(fake string) bool {
	if is, err := svc.IsWindowsService(); err != nil || !is {
		return false
	}
	svc.Run(svcName, service{fake})
	return true
}
