package main

// Ввод: джойстик gpio-keys (/dev/input/eventN) или клавиатура в тестовом режиме.

import (
	"encoding/binary"
	"io"
	"os"
	"syscall"
	"unsafe"
)

// Реальные коды кнопок джойстика (gpio-keys), НЕ стандартные KEY_ENTER/A/B из
// <linux/input.h> (28/30/48) - те никогда не совпадут с тем, что шлёт плата.
// Подтверждено чтением битовой маски KEY= в /proc/bus/input/devices.
const (
	BtnUp     = 103
	BtnDown   = 108
	BtnLeft   = 105
	BtnRight  = 106
	BtnCenter = 288
	BtnA      = 104
	BtnB      = 109

	keyQuit = 0xFFFF // только тестовый режим
)

const evKey = 1

// struct input_event: timeval (8 байт на 386, 16 на amd64), затем type, code, value.
type inputEvent struct {
	Time  syscall.Timeval
	Type  uint16
	Code  uint16
	Value int32
}

var inputEventSize = int(unsafe.Sizeof(inputEvent{}))

// parseEvents достаёт из буфера коды нажатий (EV_KEY, value 1 - нажатие;
// 0 - отпускание, 2 - автоповтор не нужны).
func parseEvents(buf []byte) []uint16 {
	var keys []uint16
	t := inputEventSize - 8
	for off := 0; off+inputEventSize <= len(buf); off += inputEventSize {
		e := buf[off : off+inputEventSize]
		typ := binary.NativeEndian.Uint16(e[t:])
		code := binary.NativeEndian.Uint16(e[t+2:])
		val := int32(binary.NativeEndian.Uint32(e[t+4:]))
		if typ == evKey && val == 1 {
			keys = append(keys, code)
		}
	}
	return keys
}

// readJoystick читает события устройства и шлёт коды нажатий в out.
func readJoystick(f *os.File, out chan<- uint16) {
	buf := make([]byte, inputEventSize*32)
	for {
		n, err := io.ReadAtLeast(f, buf, inputEventSize)
		if err != nil {
			return
		}
		n -= n % inputEventSize
		for _, k := range parseEvents(buf[:n]) {
			out <- k
		}
	}
}

// parseTermKeys переводит байты с клавиатуры в коды кнопок (тестовый режим):
// стрелки, Enter = Center, a/b = A/B, q = выход. Возвращает необработанный хвост
// (незаконченная escape-последовательность).
func parseTermKeys(b []byte) (keys []uint16, rest []byte) {
	for i := 0; i < len(b); i++ {
		switch b[i] {
		case 0x1b:
			if i+2 >= len(b) {
				return keys, b[i:]
			}
			if b[i+1] == '[' {
				switch b[i+2] {
				case 'A':
					keys = append(keys, BtnUp)
				case 'B':
					keys = append(keys, BtnDown)
				case 'C':
					keys = append(keys, BtnRight)
				case 'D':
					keys = append(keys, BtnLeft)
				}
				i += 2
			}
		case '\r', '\n', ' ':
			keys = append(keys, BtnCenter)
		case 'a', 'A':
			keys = append(keys, BtnA)
		case 'b', 'B':
			keys = append(keys, BtnB)
		case 'q', 'Q', 3: // 3 = Ctrl-C в raw-режиме
			keys = append(keys, keyQuit)
		}
	}
	return keys, nil
}

// readTerminal - клавиатура для тестового режима. На EOF (ввод из pipe) - выход.
func readTerminal(r io.Reader, out chan<- uint16) {
	buf := make([]byte, 64)
	var pending []byte
	for {
		n, err := r.Read(buf)
		if n > 0 {
			var keys []uint16
			keys, pending = parseTermKeys(append(pending, buf[:n]...))
			for _, k := range keys {
				out <- k
			}
		}
		if err != nil {
			out <- keyQuit
			return
		}
	}
}

// rawTerminal переводит tty в посимвольный режим без эха; возвращает restore.
func rawTerminal(fd int) (restore func(), ok bool) {
	var old syscall.Termios
	if ioctl(uintptr(fd), syscall.TCGETS, unsafe.Pointer(&old)) != nil {
		return func() {}, false // не терминал (pipe)
	}
	raw := old
	raw.Lflag &^= syscall.ICANON | syscall.ECHO | syscall.ISIG
	raw.Cc[syscall.VMIN], raw.Cc[syscall.VTIME] = 1, 0
	if ioctl(uintptr(fd), syscall.TCSETS, unsafe.Pointer(&raw)) != nil {
		return func() {}, false
	}
	return func() { ioctl(uintptr(fd), syscall.TCSETS, unsafe.Pointer(&old)) }, true
}
