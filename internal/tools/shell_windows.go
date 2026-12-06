//go:build windows

package tools

import (
	"strings"
	"syscall"
	"unicode/utf16"
	"unicode/utf8"
	"unsafe"
)

var (
	kernel32                = syscall.NewLazyDLL("kernel32.dll")
	procGetConsoleOutputCP  = kernel32.NewProc("GetConsoleOutputCP")
	procGetACP              = kernel32.NewProc("GetACP")
	procMultiByteToWideChar = kernel32.NewProc("MultiByteToWideChar")
)

// decodeOutput перекодирует вывод локальной оболочки в UTF-8: Windows PowerShell пишет stdout
// и stderr в кодовой странице консоли (CP866 на русской Windows), а база и модель ждут UTF-8.
func decodeOutput(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	cp, _, _ := procGetConsoleOutputCP.Call()
	if cp == 0 {
		cp, _, _ = procGetACP.Call()
	}
	if decoded := decodeCodePage(b, uint32(cp)); decoded != "" {
		return decoded
	}
	return strings.ToValidUTF8(string(b), "\uFFFD")
}

// decodeCodePage перекодирует байты из кодовой страницы Windows в UTF-8.
// Возвращает пустую строку, если перекодировка не удалась.
func decodeCodePage(b []byte, codePage uint32) string {
	if len(b) == 0 {
		return ""
	}
	wide := make([]uint16, len(b))
	n, _, _ := procMultiByteToWideChar.Call(
		uintptr(codePage), 0,
		uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)),
		uintptr(unsafe.Pointer(&wide[0])), uintptr(len(wide)),
	)
	if n == 0 {
		return ""
	}
	return string(utf16.Decode(wide[:n]))
}
