package main

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

// Windows loads its own usbprint.sys for every USB printer, so the printer can
// be opened directly, without a vendor driver.

var usbPrintGUID = windows.GUID{Data1: 0x28d78fad, Data2: 0x5a12, Data3: 0x11d1,
	Data4: [8]byte{0xae, 0x5b, 0x00, 0x00, 0xf8, 0x03, 0xa8, 0xc2}}

const ioctlGet1284ID = 0x220034

var errNoPrinter = errors.New("no Canon LBP2900 is connected and switched on")

type usbLink struct{ h windows.Handle }

func openPath(path string) (windows.Handle, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	return windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OVERLAPPED, 0)
}

func canonPaths() []string {
	list, err := windows.CM_Get_Device_Interface_List("", &usbPrintGUID, windows.CM_GET_DEVICE_INTERFACE_LIST_PRESENT)
	if err != nil {
		return nil
	}
	var out []string
	for _, p := range list {
		if strings.Contains(strings.ToLower(p), "vid_04a9") {
			out = append(out, p)
		}
	}
	return out
}

func supported(path string, h windows.Handle) bool {
	if strings.Contains(strings.ToLower(path), "pid_2676") {
		return true
	}
	l := &usbLink{h}
	buf := make([]byte, 1024)
	n, err := l.overlapped(5*time.Second, func(o *windows.Overlapped) error {
		return windows.DeviceIoControl(h, ioctlGet1284ID, nil, 0, &buf[0], uint32(len(buf)), nil, o)
	})
	id := string(buf[:n])
	return err == nil && (strings.Contains(id, "LBP2900") || strings.Contains(id, "LBP3000"))
}

func openUSB() (link, error) {
	var last error = errNoPrinter
	for _, p := range canonPaths() {
		h, err := openPath(p)
		if err != nil {
			last = fmt.Errorf("the printer is in use by another program: %w", err)
			continue
		}
		if supported(p, h) {
			return &usbLink{h}, nil
		}
		windows.CloseHandle(h)
	}
	return nil, last
}

func usbPresent() bool { return len(canonPaths()) > 0 }

func (l *usbLink) overlapped(timeout time.Duration, start func(*windows.Overlapped) error) (int, error) {
	ev, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(ev)
	o := &windows.Overlapped{HEvent: ev}
	if err := start(o); err != nil && err != windows.ERROR_IO_PENDING {
		return 0, err
	}
	var n uint32
	if s, _ := windows.WaitForSingleObject(ev, uint32(timeout.Milliseconds())); s != windows.WAIT_OBJECT_0 {
		windows.CancelIoEx(l.h, o)
		// the buffer must stay valid until the request has really ended
		if windows.GetOverlappedResult(l.h, o, &n, true) == nil && n > 0 {
			return int(n), nil
		}
		return 0, errors.New("timed out")
	}
	err = windows.GetOverlappedResult(l.h, o, &n, false)
	return int(n), err
}

func (l *usbLink) Write(p []byte) error {
	for len(p) > 0 {
		c := p[:min(len(p), 4096)]
		// long: the printer pauses reading while its memory is busy
		n, err := l.overlapped(60*time.Second, func(o *windows.Overlapped) error {
			return windows.WriteFile(l.h, c, nil, o)
		})
		if err != nil {
			return err
		}
		if n == 0 {
			return errors.New("the printer does not accept data")
		}
		p = p[n:]
	}
	return nil
}

func (l *usbLink) Read(timeout time.Duration) ([]byte, error) {
	buf := make([]byte, 4096)
	for end := time.Now().Add(timeout); ; {
		left := time.Until(end)
		if left <= 0 {
			return nil, errors.New("timed out")
		}
		n, err := l.overlapped(left, func(o *windows.Overlapped) error {
			return windows.ReadFile(l.h, buf, nil, o)
		})
		if err != nil {
			return nil, err
		}
		if n > 0 {
			return buf[:n], nil
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (l *usbLink) Close() error { return windows.CloseHandle(l.h) }
