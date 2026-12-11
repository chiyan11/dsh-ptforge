//go:build windows

// Package winapi wraps the Win32 calls the runtime half of the engine needs
// (window discovery, synthetic input, clipboard, screen capture).
//
// The process deliberately never declares DPI awareness: Python's ptforge is
// DPI unaware, so the OS virtualises coordinates and screen metrics for it.
// Declaring awareness here would change screenshot resolution and the meaning
// of every mouse coordinate the Python version calibrated.
package winapi

import (
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"syscall"
	"time"
	"unsafe"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")

	procEnumWindows            = user32.NewProc("EnumWindows")
	procIsWindowVisible        = user32.NewProc("IsWindowVisible")
	procGetWindowTextLengthW   = user32.NewProc("GetWindowTextLengthW")
	procGetWindowTextW         = user32.NewProc("GetWindowTextW")
	procGetWindowThreadProcess = user32.NewProc("GetWindowThreadProcessId")
	procGetForegroundWindow    = user32.NewProc("GetForegroundWindow")
	procShowWindow             = user32.NewProc("ShowWindow")
	procBringWindowToTop       = user32.NewProc("BringWindowToTop")
	procSetForegroundWindow    = user32.NewProc("SetForegroundWindow")
	procSetFocus               = user32.NewProc("SetFocus")
	procAttachThreadInput      = user32.NewProc("AttachThreadInput")
	procGetWindowRect          = user32.NewProc("GetWindowRect")
	procSetCursorPos           = user32.NewProc("SetCursorPos")
	procSendInput              = user32.NewProc("SendInput")
	procOpenClipboard          = user32.NewProc("OpenClipboard")
	procEmptyClipboard         = user32.NewProc("EmptyClipboard")
	procCloseClipboard         = user32.NewProc("CloseClipboard")
	procSetClipboardData       = user32.NewProc("SetClipboardData")
	procGetClipboardData       = user32.NewProc("GetClipboardData")
	procGetDC                  = user32.NewProc("GetDC")
	procReleaseDC              = user32.NewProc("ReleaseDC")
	procGetSystemMetrics       = user32.NewProc("GetSystemMetrics")

	procGetCurrentThreadId = kernel32.NewProc("GetCurrentThreadId")
	procGlobalAlloc        = kernel32.NewProc("GlobalAlloc")
	procGlobalLock         = kernel32.NewProc("GlobalLock")
	procGlobalUnlock       = kernel32.NewProc("GlobalUnlock")
	procGlobalFree         = kernel32.NewProc("GlobalFree")
	procGlobalSize         = kernel32.NewProc("GlobalSize")
	procRtlMoveMemory      = kernel32.NewProc("RtlMoveMemory")

	procCreateCompatibleDC     = gdi32.NewProc("CreateCompatibleDC")
	procCreateCompatibleBitmap = gdi32.NewProc("CreateCompatibleBitmap")
	procSelectObject           = gdi32.NewProc("SelectObject")
	procBitBlt                 = gdi32.NewProc("BitBlt")
	procDeleteObject           = gdi32.NewProc("DeleteObject")
	procDeleteDC               = gdi32.NewProc("DeleteDC")
	procGetDIBits              = gdi32.NewProc("GetDIBits")
)

// Window is one visible top level window.
type Window struct {
	Hwnd  uintptr
	Title string
}

// ListWindows returns visible top level windows whose title contains needle
// (case insensitive); an empty needle matches every titled window.
func ListWindows(needle string) []Window {
	needle = lower(needle)
	found := []Window{}
	callback := syscall.NewCallback(func(hwnd uintptr, _ uintptr) uintptr {
		if visible, _, _ := procIsWindowVisible.Call(hwnd); visible == 0 {
			return 1
		}
		length, _, _ := procGetWindowTextLengthW.Call(hwnd)
		if length == 0 {
			return 1
		}
		buf := make([]uint16, int(length)+1)
		procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		title := syscall.UTF16ToString(buf)
		if contains(lower(title), needle) {
			found = append(found, Window{Hwnd: hwnd, Title: title})
		}
		return 1
	})
	procEnumWindows.Call(callback, 0)
	return found
}

// WindowsOfPID returns visible top level windows owned by pid.
func WindowsOfPID(pid int) []Window {
	found := []Window{}
	callback := syscall.NewCallback(func(hwnd uintptr, _ uintptr) uintptr {
		var owner uint32
		procGetWindowThreadProcess.Call(hwnd, uintptr(unsafe.Pointer(&owner)))
		if owner != uint32(pid) {
			return 1
		}
		if visible, _, _ := procIsWindowVisible.Call(hwnd); visible == 0 {
			return 1
		}
		length, _, _ := procGetWindowTextLengthW.Call(hwnd)
		buf := make([]uint16, int(length)+1)
		procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		found = append(found, Window{Hwnd: hwnd, Title: syscall.UTF16ToString(buf)})
		return 1
	})
	procEnumWindows.Call(callback, 0)
	return found
}

// Foreground returns the foreground window handle and title.
func Foreground() Window {
	hwnd, _, _ := procGetForegroundWindow.Call()
	length, _, _ := procGetWindowTextLengthW.Call(hwnd)
	buf := make([]uint16, int(length)+1)
	procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return Window{Hwnd: hwnd, Title: syscall.UTF16ToString(buf)}
}

func threadOf(hwnd uintptr) uintptr {
	id, _, _ := procGetWindowThreadProcess.Call(hwnd, 0)
	return id
}

// Activate brings hwnd to the foreground, maximising it when requested.
func Activate(hwnd uintptr, maximize bool) bool {
	const swRestore = 9
	sw := uintptr(swRestore)
	if maximize {
		sw = 3 // SW_MAXIMIZE
	}
	procShowWindow.Call(hwnd, uintptr(swRestore))
	procShowWindow.Call(hwnd, sw)
	for attempt := 0; attempt < 4; attempt++ {
		foreground, _, _ := procGetForegroundWindow.Call()
		if foreground == hwnd {
			return true
		}
		current, _, _ := procGetCurrentThreadId.Call()
		attached := false
		if foreground != 0 {
			fgThread := threadOf(foreground)
			if fgThread != 0 {
				ok, _, _ := procAttachThreadInput.Call(current, fgThread, 1)
				attached = ok != 0
			}
		}
		procBringWindowToTop.Call(hwnd)
		procSetForegroundWindow.Call(hwnd)
		procSetFocus.Call(hwnd)
		if attached {
			procAttachThreadInput.Call(current, threadOf(foreground), 0)
		}
		time.Sleep(250 * time.Millisecond)
		foreground, _, _ = procGetForegroundWindow.Call()
		if foreground == hwnd {
			return true
		}
	}
	return false
}

// Maximize shows hwnd maximised and brings it to the foreground.
func Maximize(hwnd uintptr) {
	procShowWindow.Call(hwnd, 3) // SW_MAXIMIZE
	procSetForegroundWindow.Call(hwnd)
}

// Mouse and keyboard input ---------------------------------------------------

const (
	mouseLeftDown   = 0x0002
	mouseLeftUp     = 0x0004
	mouseRightDown  = 0x0008
	mouseRightUp    = 0x0010
	keyEventKeyUp   = 0x0002
	keyEventUnicode = 0x0004
	inputMouse      = 0
	inputKeyboard   = 1
)

// input mirrors the 64-bit Windows INPUT structure: a 4 byte type plus the
// 32 byte union (MOUSEINPUT is the largest member and starts 8 bytes in).
type input struct {
	Type uint32
	_    uint32
	Data [32]byte
}

func putUint32(buf []byte, offset int, value uint32) {
	buf[offset] = byte(value)
	buf[offset+1] = byte(value >> 8)
	buf[offset+2] = byte(value >> 16)
	buf[offset+3] = byte(value >> 24)
}

func putUint16(buf []byte, offset int, value uint16) {
	buf[offset] = byte(value)
	buf[offset+1] = byte(value >> 8)
}

func mouseInput(flags uint32, x, y int) input {
	var in input
	in.Type = inputMouse
	putUint32(in.Data[:], 0, uint32(int32(x)))
	putUint32(in.Data[:], 4, uint32(int32(y)))
	putUint32(in.Data[:], 12, flags)
	return in
}

func keyInput(vk, scan uint16, flags uint32) input {
	var in input
	in.Type = inputKeyboard
	putUint16(in.Data[:], 0, vk)
	putUint16(in.Data[:], 2, scan)
	putUint32(in.Data[:], 4, flags)
	return in
}

func send(inputs []input) {
	if len(inputs) == 0 {
		return
	}
	procSendInput.Call(uintptr(len(inputs)), uintptr(unsafe.Pointer(&inputs[0])), unsafe.Sizeof(input{}))
}

// Move places the cursor at (x, y).
func Move(x, y int) {
	procSetCursorPos.Call(uintptr(x), uintptr(y))
	time.Sleep(50 * time.Millisecond)
}

// Click clicks the left or right mouse button at (x, y).
func Click(x, y int, button string) {
	down, up := uint32(mouseLeftDown), uint32(mouseLeftUp)
	if button == "right" {
		down, up = mouseRightDown, mouseRightUp
	}
	Move(x, y)
	send([]input{mouseInput(down, x, y)})
	time.Sleep(40 * time.Millisecond)
	send([]input{mouseInput(up, x, y)})
	time.Sleep(80 * time.Millisecond)
}

// MouseDown presses the left button at the current cursor position.
func MouseDown() { send([]input{mouseInput(mouseLeftDown, 0, 0)}) }

// MouseUp releases the left button at the current cursor position.
func MouseUp() { send([]input{mouseInput(mouseLeftUp, 0, 0)}) }

// DoubleClick clicks twice at (x, y).
func DoubleClick(x, y int) {
	Move(x, y)
	for i := 0; i < 2; i++ {
		send([]input{mouseInput(mouseLeftDown, x, y)})
		time.Sleep(30 * time.Millisecond)
		send([]input{mouseInput(mouseLeftUp, x, y)})
		time.Sleep(120 * time.Millisecond)
	}
}

// TypeText types a string as unicode, one code point at a time.
func TypeText(text string) {
	for _, char := range text {
		scan := uint16(char)
		send([]input{
			keyInput(0, scan, keyEventUnicode),
			keyInput(0, scan, keyEventUnicode|keyEventKeyUp),
		})
		time.Sleep(12 * time.Millisecond)
	}
}

var virtualKeys = map[string]uint16{
	"enter": 0x0D, "tab": 0x09, "esc": 0x1B, "space": 0x20, "back": 0x08,
	"up": 0x26, "down": 0x28, "ctrl": 0x11, "control": 0x11, "shift": 0x10,
	"alt": 0x12, "win": 0x5B,
}

func vkOf(key string) (uint16, error) {
	if vk, ok := virtualKeys[key]; ok {
		return vk, nil
	}
	runes := []rune(key)
	if len(runes) == 1 {
		return uint16(runes[0]), nil
	}
	return 0, fmt.Errorf("unknown key name: %s", repr(key))
}

// Press types one named key or character.
func Press(key string) error {
	vk, err := vkOf(key)
	if err != nil {
		return err
	}
	send([]input{keyInput(vk, 0, 0)})
	send([]input{keyInput(vk, 0, keyEventKeyUp)})
	time.Sleep(50 * time.Millisecond)
	return nil
}

// Hotkey presses keys in order and releases them in reverse.
func Hotkey(keys ...string) error {
	vks := make([]uint16, len(keys))
	for i, key := range keys {
		vk, err := vkOf(key)
		if err != nil {
			return err
		}
		vks[i] = vk
	}
	for _, vk := range vks {
		send([]input{keyInput(vk, 0, 0)})
		time.Sleep(20 * time.Millisecond)
	}
	for i := len(vks) - 1; i >= 0; i-- {
		send([]input{keyInput(vks[i], 0, keyEventKeyUp)})
		time.Sleep(20 * time.Millisecond)
	}
	return nil
}

// Clipboard ------------------------------------------------------------------

const cfUnicodeText = 13
const gmemMoveable = 0x0002

func openClipboard(tries int) bool {
	for i := 0; i < tries; i++ {
		ok, _, _ := procOpenClipboard.Call(0)
		if ok != 0 {
			return true
		}
		time.Sleep(100 * time.Millisecond)
	}
	return false
}

// SetClipboard puts unicode text on the clipboard.
func SetClipboard(text string) bool {
	encoded := syscall.StringToUTF16(text)
	data := (*[1 << 30]byte)(unsafe.Pointer(&encoded[0]))[: len(encoded)*2 : len(encoded)*2]
	if !openClipboard(10) {
		return false
	}
	defer procCloseClipboard.Call()
	procEmptyClipboard.Call()
	handle, _, _ := procGlobalAlloc.Call(gmemMoveable, uintptr(len(data)))
	if handle == 0 {
		return false
	}
	pointer, _, _ := procGlobalLock.Call(handle)
	if pointer == 0 {
		procGlobalFree.Call(handle)
		return false
	}
	// Copy through RtlMoveMemory instead of converting the uintptr returned by
	// GlobalLock into a Go pointer: the OS owns that memory, and checkptr
	// (rightly) cannot verify a Go slice built from it.
	if len(data) > 0 {
		procRtlMoveMemory.Call(pointer, uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)))
	}
	procGlobalUnlock.Call(handle)
	ok, _, _ := procSetClipboardData.Call(cfUnicodeText, handle)
	return ok != 0
}

// GetClipboard reads unicode text from the clipboard ("" when unavailable).
func GetClipboard() string {
	if !openClipboard(10) {
		return ""
	}
	defer procCloseClipboard.Call()
	handle, _, _ := procGetClipboardData.Call(cfUnicodeText)
	if handle == 0 {
		return ""
	}
	pointer, _, _ := procGlobalLock.Call(handle)
	if pointer == 0 {
		return ""
	}
	defer procGlobalUnlock.Call(handle)
	size, _, _ := procGlobalSize.Call(handle)
	limit := int(size) / 2
	if limit <= 0 {
		limit = 1 << 20
	}
	if limit > 1<<20 {
		limit = 1 << 20
	}
	units := make([]uint16, limit)
	if limit > 0 {
		procRtlMoveMemory.Call(uintptr(unsafe.Pointer(&units[0])), pointer, uintptr(limit*2))
	}
	for i, unit := range units {
		if unit == 0 {
			return syscall.UTF16ToString(units[:i])
		}
	}
	return syscall.UTF16ToString(units)
}

// Windows and geometry -------------------------------------------------------

// WindowRect returns a window's (left, top, right, bottom) in screen pixels.
func WindowRect(hwnd uintptr) (int, int, int, int, error) {
	type rect struct{ Left, Top, Right, Bottom int32 }
	var bounds rect
	ok, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&bounds)))
	if ok == 0 {
		return 0, 0, 0, 0, fmt.Errorf("GetWindowRect failed for %d", hwnd)
	}
	return int(bounds.Left), int(bounds.Top), int(bounds.Right), int(bounds.Bottom), nil
}

// Screenshot captures the primary screen (or a region) to a PNG file.
func Screenshot(path string, region *[4]int) (string, error) {
	width, _, _ := procGetSystemMetrics.Call(0)
	height, _, _ := procGetSystemMetrics.Call(1)
	img, err := grab(int(width), int(height))
	if err != nil {
		return "", err
	}
	if region != nil {
		img = crop(img, region[0], region[1], region[2], region[3])
	}
	out := filepath.FromSlash(path)
	if err := os.MkdirAll(filepath.Dir(out), 0o777); err != nil {
		return "", err
	}
	file, err := os.Create(out)
	if err != nil {
		return "", err
	}
	defer file.Close()
	if err := png.Encode(file, img); err != nil {
		return "", err
	}
	return out, nil
}

func crop(source *image.NRGBA, left, top, width, height int) *image.NRGBA {
	out := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		sy := top + y
		if sy < 0 || sy >= source.Bounds().Dy() {
			continue
		}
		for x := 0; x < width; x++ {
			sx := left + x
			if sx < 0 || sx >= source.Bounds().Dx() {
				continue
			}
			copy(out.Pix[y*out.Stride+x*4:y*out.Stride+x*4+4], source.Pix[sy*source.Stride+sx*4:sy*source.Stride+sx*4+4])
		}
	}
	return out
}

func grab(width, height int) (*image.NRGBA, error) {
	if width <= 0 || height <= 0 {
		return nil, fmt.Errorf("screen capture got an empty display")
	}
	screen, _, _ := procGetDC.Call(0)
	if screen == 0 {
		return nil, fmt.Errorf("GetDC failed")
	}
	defer procReleaseDC.Call(0, screen)
	memory, _, _ := procCreateCompatibleDC.Call(screen)
	if memory == 0 {
		return nil, fmt.Errorf("CreateCompatibleDC failed")
	}
	defer procDeleteDC.Call(memory)
	bitmap, _, _ := procCreateCompatibleBitmap.Call(screen, uintptr(width), uintptr(height))
	if bitmap == 0 {
		return nil, fmt.Errorf("CreateCompatibleBitmap failed")
	}
	defer procDeleteObject.Call(bitmap)
	procSelectObject.Call(memory, bitmap)
	const srcCopy = 0x00CC0020
	ok, _, _ := procBitBlt.Call(memory, 0, 0, uintptr(width), uintptr(height), screen, 0, 0, srcCopy)
	if ok == 0 {
		return nil, fmt.Errorf("BitBlt failed")
	}

	type bitmapInfoHeader struct {
		Size          uint32
		Width         int32
		Height        int32
		Planes        uint16
		BitCount      uint16
		Compression   uint32
		SizeImage     uint32
		XPelsPerMeter int32
		YPelsPerMeter int32
		ClrUsed       uint32
		ClrImportant  uint32
	}
	type bitmapInfo struct {
		Header bitmapInfoHeader
		Colors [1]uint32
	}
	info := bitmapInfo{}
	info.Header.Size = uint32(unsafe.Sizeof(info.Header))
	info.Header.Width = int32(width)
	info.Header.Height = -int32(height) // top-down rows
	info.Header.Planes = 1
	info.Header.BitCount = 32
	pixels := make([]byte, width*height*4)
	lines, _, _ := procGetDIBits.Call(memory, bitmap, 0, uintptr(height),
		uintptr(unsafe.Pointer(&pixels[0])), uintptr(unsafe.Pointer(&info)), 0)
	if lines == 0 {
		return nil, fmt.Errorf("GetDIBits failed")
	}
	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		row := pixels[y*width*4:]
		target := img.Pix[y*img.Stride:]
		for x := 0; x < width; x++ {
			b, g, r := row[x*4], row[x*4+1], row[x*4+2]
			target[x*4] = r
			target[x*4+1] = g
			target[x*4+2] = b
			target[x*4+3] = 255
		}
	}
	return img, nil
}

func lower(text string) string {
	out := make([]rune, 0, len(text))
	for _, r := range text {
		if r >= 'A' && r <= 'Z' {
			r += 'a' - 'A'
		}
		out = append(out, r)
	}
	return string(out)
}

func contains(text, needle string) bool {
	if needle == "" {
		return true
	}
	for i := 0; i+len(needle) <= len(text); i++ {
		if text[i:i+len(needle)] == needle {
			return true
		}
	}
	return false
}

func repr(text string) string {
	return "'" + text + "'"
}
