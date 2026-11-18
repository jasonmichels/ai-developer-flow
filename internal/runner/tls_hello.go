package runner

import (
	"encoding/binary"
	"errors"
	"io"
	"strings"
)

// readClientHello only permits a bounded, ordinary TLS ClientHello. The proxy
// binds the cleartext server name to the CONNECT destination before forwarding
// any bytes; otherwise a shared CDN address would enable domain fronting.
func readClientHello(r io.Reader) ([]byte, string, error) {
	var wire, handshake []byte
	for len(wire) < 128<<10 {
		header := make([]byte, 5)
		if _, err := io.ReadFull(r, header); err != nil {
			return nil, "", err
		}
		length := int(binary.BigEndian.Uint16(header[3:]))
		if header[0] != 22 || header[1] != 3 || header[2] < 1 || header[2] > 3 || length == 0 || length > 18432 {
			return nil, "", errors.New("unsupported TLS record")
		}
		payload := make([]byte, length)
		if _, err := io.ReadFull(r, payload); err != nil {
			return nil, "", err
		}
		wire = append(wire, header...)
		wire = append(wire, payload...)
		handshake = append(handshake, payload...)
		if len(handshake) < 4 {
			continue
		}
		if handshake[0] != 1 {
			return nil, "", errors.New("TLS ClientHello required")
		}
		want := int(handshake[1])<<16 | int(handshake[2])<<8 | int(handshake[3])
		if want > 65536 || want < 38 {
			return nil, "", errors.New("invalid ClientHello size")
		}
		if len(handshake) < want+4 {
			continue
		}
		if len(handshake) != want+4 {
			return nil, "", errors.New("unexpected handshake data")
		}
		host, err := clientHelloSNI(handshake[4:])
		return wire, host, err
	}
	return nil, "", errors.New("TLS handshake exceeds limit")
}

func clientHelloSNI(data []byte) (string, error) {
	if len(data) < 35 || data[0] != 3 || data[1] > 3 {
		return "", errors.New("invalid ClientHello")
	}
	pos := 34
	skipVector := func(bytes int) bool {
		if pos+bytes > len(data) {
			return false
		}
		n := int(data[pos])
		if bytes == 2 {
			n = int(binary.BigEndian.Uint16(data[pos:]))
		}
		pos += bytes
		if pos+n > len(data) {
			return false
		}
		pos += n
		return true
	}
	if !skipVector(1) || !skipVector(2) || !skipVector(1) || pos+2 > len(data) {
		return "", errors.New("truncated ClientHello")
	}
	total := int(binary.BigEndian.Uint16(data[pos:]))
	pos += 2
	if pos+total != len(data) {
		return "", errors.New("invalid TLS extensions")
	}
	name := ""
	seen := map[uint16]bool{}
	for pos < len(data) {
		if pos+4 > len(data) {
			return "", errors.New("truncated TLS extension")
		}
		kind := binary.BigEndian.Uint16(data[pos:])
		size := int(binary.BigEndian.Uint16(data[pos+2:]))
		pos += 4
		if pos+size > len(data) || seen[kind] {
			return "", errors.New("invalid or duplicate TLS extension")
		}
		seen[kind] = true
		ext := data[pos : pos+size]
		pos += size
		if kind == 0xfe0d || kind == 0xffce {
			return "", errors.New("encrypted ClientHello is not allowed")
		}
		if !knownTLSExtension(kind) {
			return "", errors.New("unsupported TLS extension")
		}
		if kind != 0 {
			continue
		}
		if len(ext) < 5 || int(binary.BigEndian.Uint16(ext)) != len(ext)-2 || ext[2] != 0 || int(binary.BigEndian.Uint16(ext[3:])) != len(ext)-5 {
			return "", errors.New("invalid or multiple TLS server names")
		}
		name = strings.ToLower(string(ext[5:]))
		if name == "" || len(name) > 253 || strings.ContainsAny(name, "/\\@:\x00 \r\n") || strings.HasSuffix(name, ".") {
			return "", errors.New("invalid TLS server name")
		}
	}
	if name == "" {
		return "", errors.New("TLS server name is required")
	}
	return name, nil
}

func knownTLSExtension(kind uint16) bool {
	// Registered extensions used by current rustls, BoringSSL, and Go clients.
	// Unknown non-GREASE extensions fail closed instead of hiding an alternate
	// encrypted server name from this boundary.
	switch kind {
	case 0, 1, 5, 10, 11, 13, 16, 18, 21, 22, 23, 27, 28, 34, 35, 41, 42, 43, 44, 45, 47, 49, 50, 51, 57, 17513, 17613, 65281:
		return true
	}
	return kind&0x0f0f == 0x0a0a && byte(kind>>8) == byte(kind)
}
