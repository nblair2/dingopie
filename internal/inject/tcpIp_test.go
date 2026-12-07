//go:build !windows

package inject

import (
	"bytes"
	"errors"
	"testing"

	"github.com/gopacket/gopacket"
	"github.com/gopacket/gopacket/layers"
	"github.com/nblair2/dingopie/internal"
)

// baseIPv4TCPPacket returns a minimal well-formed 40-byte IPv4 (20-byte header, no
// options) / TCP (20-byte header, no options) packet with an empty payload.
func baseIPv4TCPPacket() []byte {
	pkt := make([]byte, 40)
	pkt[0] = 0x45 // version 4, IHL 5 (20 bytes)
	pkt[9] = 6    // protocol TCP

	// TCP header starts at offset 20; data offset field (upper nibble of byte 12) = 5 (20 bytes).
	pkt[20+12] = 0x50

	return pkt
}

func TestFindIPv4TCPHeader_Errors(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name         string
		pkt          []byte
		wantSentinel error
	}{
		{
			name:         "too short for IPv4 header",
			pkt:          make([]byte, 10),
			wantSentinel: ErrPacketTooShortIPv4Header,
		},
		{
			name: "not IPv4",
			pkt: func() []byte {
				pkt := baseIPv4TCPPacket()
				pkt[0] = 0x65 // version 6

				return pkt
			}(),
			wantSentinel: ErrNotIPv4,
		},
		{
			name: "not TCP",
			pkt: func() []byte {
				pkt := baseIPv4TCPPacket()
				pkt[9] = 17 // UDP

				return pkt
			}(),
			wantSentinel: ErrNotTCP,
		},
		{
			name: "too short for TCP header",
			pkt: func() []byte {
				pkt := baseIPv4TCPPacket()

				return pkt[:25] // IP header (20) + 5 bytes, not enough for a 20-byte TCP header
			}(),
			wantSentinel: ErrPacketTooShortTCPHeader,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			_, err := findIPv4TCPHeader(tc.pkt)
			if !errors.Is(err, tc.wantSentinel) {
				t.Errorf("errors.Is(err, %v) = false, err: %v", tc.wantSentinel, err)
			}
		})
	}
}

func TestFindIPv4TCPHeader_Success(t *testing.T) {
	t.Parallel()

	pkt := baseIPv4TCPPacket()

	ipHdrLen, err := findIPv4TCPHeader(pkt)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if ipHdrLen != 20 {
		t.Errorf("ipHdrLen = %d, want 20", ipHdrLen)
	}
}

func TestFindDNP3InIPPacket_Errors(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name         string
		pkt          []byte
		wantSentinel error
	}{
		{
			name:         "underlying IPv4/TCP error propagates",
			pkt:          make([]byte, 10),
			wantSentinel: ErrPacketTooShortIPv4Header,
		},
		{
			name:         "too short for DNP3 magic bytes",
			pkt:          baseIPv4TCPPacket(), // 40 bytes total, nothing past the TCP header
			wantSentinel: ErrPacketTooShortDNP3Magic,
		},
		{
			name: "DNP3 magic bytes not found",
			pkt: func() []byte {
				pkt := baseIPv4TCPPacket()

				return append(pkt, 0x00, 0x00)
			}(),
			wantSentinel: ErrNoDNP3Magic,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			_, _, err := findDNP3InIPPacket(tc.pkt)
			if !errors.Is(err, tc.wantSentinel) {
				t.Errorf("errors.Is(err, %v) = false, err: %v", tc.wantSentinel, err)
			}
		})
	}
}

func TestFindDNP3InIPPacket_Success(t *testing.T) {
	t.Parallel()

	pkt := append(baseIPv4TCPPacket(), 0x05, 0x64)

	ipHdrLen, tcpHdrLen, err := findDNP3InIPPacket(pkt)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if ipHdrLen != 20 || tcpHdrLen != 20 {
		t.Errorf("ipHdrLen, tcpHdrLen = %d, %d, want 20, 20", ipHdrLen, tcpHdrLen)
	}
}

func TestPacketDNP3RoundTrip(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name  string
		extra []byte
	}{
		{"known objects", nil},
		{"unknown objects", []byte{0xff, 1, 0, 0, 0, 0xde, 0xad}},
		{"partial device attribute", []byte{0, 2, 0, 0, 0, 1, 255, 3}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			frame := internal.NewDNP3ResponseFrame()

			_, err := internal.MakeDNP3Bytes(&frame, internal.DNP3ReadClass1, nil)
			if err != nil {
				t.Fatal(err)
			}

			frame.UserData = append(frame.UserData, tc.extra...)
			buf := gopacket.NewSerializeBuffer()

			err = frame.SerializeTo(
				buf,
				gopacket.SerializeOptions{FixLengths: true, ComputeChecksums: true},
			)
			if err != nil {
				t.Fatal(err)
			}

			original := append(baseIPv4TCPPacket(), buf.Bytes()...)
			rebuildChecksums(original, 20)

			payload := []byte{0xde, 0xad, 0xbe, 0xef}

			injected, consumed, err := injectIntoPacket(original, payload, injectMarker)
			if err != nil {
				t.Fatal(err)
			}

			if consumed != len(payload) {
				t.Fatalf("consumed %d bytes, want %d", consumed, len(payload))
			}

			var decoded layers.DNP3

			// The intentionally partial object may return an application decode error.
			_ = decoded.DecodeFromBytes(injected[40:], gopacket.NilDecodeFeedback)
			if !decoded.CRCValid() {
				t.Fatal("modified frame has invalid CRCs")
			}

			wantUserData := append(bytes.Clone(frame.UserData), injectMarker...)
			wantUserData[0] = 0xC0 | frame.Transport.Seq
			wantUserData = append(wantUserData, payload...)

			if !bytes.Equal(decoded.UserData, wantUserData) {
				t.Fatalf("user data changed: got %x, want %x", decoded.UserData, wantUserData)
			}

			kind, got, cleaned, err := extractFromPacket(injected)
			if err != nil {
				t.Fatal(err)
			}

			if kind != markerData || !bytes.Equal(got, payload) {
				t.Fatalf("extracted kind=%v, data=%x", kind, got)
			}

			if !bytes.Equal(cleaned, original) {
				t.Fatalf("cleaned packet differs:\ngot  %x\nwant %x", cleaned, original)
			}

			for _, offset := range []int{48, len(injected) - 1} {
				badCRC := bytes.Clone(injected)
				badCRC[offset] ^= 1

				unchanged, n, err := injectIntoPacket(badCRC, payload, injectMarker)
				if err != nil || n != 0 || !bytes.Equal(unchanged, badCRC) {
					t.Fatalf("inject modified bad-CRC packet: consumed=%d, err=%v", n, err)
				}

				kind, _, unchanged, err := extractFromPacket(badCRC)
				if err != nil || kind != markerNone || !bytes.Equal(unchanged, badCRC) {
					t.Fatalf("extract modified bad-CRC packet: kind=%v, err=%v", kind, err)
				}
			}
		})
	}
}
