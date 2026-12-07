package internal_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/gopacket/gopacket"
	"github.com/gopacket/gopacket/layers"
	"github.com/nblair2/dingopie/internal"
)

// makeFrame builds a single DNP3 frame from headerDataPairs using a fresh
// response frame. Test helper — fails the test on construction error.
func makeFrame(t *testing.T, headerDataPairs ...[]byte) []byte {
	t.Helper()

	frame := internal.NewDNP3ResponseFrame()

	bytes, err := internal.MakeDNP3Bytes(&frame, headerDataPairs...)
	if err != nil {
		t.Fatalf("makeFrame: %v", err)
	}

	return bytes
}

func TestSplitDNP3Frames(t *testing.T) {
	t.Parallel()

	singleFrame := makeFrame(t, internal.DNP3ReadClass1, nil)
	twoFrames := append(append([]byte{}, singleFrame...), singleFrame...)

	cases := []struct {
		name      string
		input     []byte
		wantCount int
		wantErr   string
	}{
		{
			name:      "empty input returns no frames",
			input:     []byte{},
			wantCount: 0,
		},
		{
			name:      "single valid frame",
			input:     singleFrame,
			wantCount: 1,
		},
		{
			name:      "two concatenated valid frames",
			input:     twoFrames,
			wantCount: 2,
		},
		{
			name:    "bad start bytes returns error",
			input:   []byte{0x00, 0x00, 0x05, 0xC4, 0x01, 0x00, 0x00, 0x04, 0xE9, 0x21},
			wantErr: "does not start with",
		},
		{
			name:    "declared length below minimum",
			input:   []byte{0x05, 0x64, 0x04, 0xC4, 0x01, 0x00, 0x00, 0x04, 0xE9, 0x21},
			wantErr: "link length below minimum",
		},
		{
			name:    "declared length runs past buffer end",
			input:   singleFrame[:len(singleFrame)-3],
			wantErr: "incomplete DNP3 frame",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			frames, err := internal.SplitDNP3Frames(tc.input)

			if tc.wantErr != "" {
				if err == nil {
					t.Fatalf("expected error containing %q, got nil", tc.wantErr)
				}

				if !strings.Contains(err.Error(), tc.wantErr) {
					t.Errorf("error %q does not contain %q", err.Error(), tc.wantErr)
				}

				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if len(frames) != tc.wantCount {
				t.Fatalf("got %d frames, want %d", len(frames), tc.wantCount)
			}

			// Each returned slice must itself parse as a valid DNP3 frame.
			for i, f := range frames {
				var decoded layers.DNP3

				parseErr := decoded.DecodeFromBytes(f, gopacket.NilDecodeFeedback)
				if parseErr != nil {
					t.Errorf("frame[%d] does not parse: %v", i, parseErr)
				}
			}
		})
	}
}

func TestGetObjectDataFromDNP3Bytes(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name        string
		headerPairs [][]byte
		wantHeaders [][]byte
		wantData    [][]byte
		wantErr     string
	}{
		{
			name:        "single no-data header (DNP3ReadClass1)",
			headerPairs: [][]byte{internal.DNP3ReadClass1, nil},
			wantHeaders: [][]byte{internal.DNP3ReadClass1},
			wantData:    [][]byte{nil},
		},
		{
			name: "single data header with one analog point (DNP3G30V3Q0)",
			headerPairs: [][]byte{
				internal.DNP3G30V3Q0, {0xDE, 0xAD, 0xBE, 0xEF},
			},
			wantHeaders: [][]byte{internal.DNP3G30V3Q0},
			wantData:    [][]byte{{0xDE, 0xAD, 0xBE, 0xEF}},
		},
		{
			name: "two no-data headers in same frame",
			headerPairs: [][]byte{
				internal.DNP3ReadClass1, nil,
				internal.DNP3ReadClass2, nil,
			},
			wantHeaders: [][]byte{internal.DNP3ReadClass1, internal.DNP3ReadClass2},
			wantData:    [][]byte{nil, nil},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			frameBytes := makeFrame(t, tc.headerPairs...)

			gotHeaders, gotData, err := internal.GetObjectDataFromDNP3Bytes(frameBytes)
			if tc.wantErr != "" {
				if err == nil {
					t.Fatalf("expected error containing %q, got nil", tc.wantErr)
				}

				if !strings.Contains(err.Error(), tc.wantErr) {
					t.Errorf("error %q does not contain %q", err.Error(), tc.wantErr)
				}

				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if diff := cmp.Diff(tc.wantHeaders, gotHeaders); diff != "" {
				t.Errorf("headers mismatch (-want +got):\n%s", diff)
			}

			if diff := cmp.Diff(tc.wantData, gotData); diff != "" {
				t.Errorf("data mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestGetObjectDataFromDNP3Bytes_ParseError(t *testing.T) {
	t.Parallel()

	// Truncated header bytes — too short to be a frame.
	_, _, err := internal.GetObjectDataFromDNP3Bytes([]byte{0x05, 0x64})
	if err == nil {
		t.Fatal("expected error for truncated frame, got nil")
	}
}

func TestDNP3RejectsBadCRC(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name   string
		offset int
	}{
		{"header CRC", 8},
		{"user-data CRC", -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			wire := makeFrame(t, internal.DNP3ReadClass1, nil)
			offset := tc.offset

			if offset < 0 {
				offset += len(wire)
			}

			wire[offset] ^= 1

			_, _, err := internal.GetObjectDataFromDNP3Bytes(wire)
			if !errors.Is(err, internal.ErrCRCMismatch) {
				t.Errorf("GetObjectDataFromDNP3Bytes: got %v, want CRC mismatch", err)
			}

			_, err = internal.SplitDNP3Frames(wire)
			if !errors.Is(err, internal.ErrCRCMismatch) {
				t.Errorf("SplitDNP3Frames: got %v, want CRC mismatch", err)
			}
		})
	}
}

func TestMakeDNP3Bytes_Errors(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name         string
		headerPairs  [][]byte
		wantErr      string
		wantSentinel error
	}{
		{
			name:         "odd number of arguments",
			headerPairs:  [][]byte{internal.DNP3ReadClass1},
			wantErr:      "must be in pairs",
			wantSentinel: internal.ErrOddHeaderDataPairs,
		},
		{
			name: "unknown header",
			headerPairs: [][]byte{
				{0xFF, 0xFF, 0x00}, nil,
			},
			wantErr:      "unknown object header",
			wantSentinel: internal.ErrUnsupportedObject,
		},
		{
			name: "data length not a multiple of point size",
			headerPairs: [][]byte{
				// DNP3G30V3Q0 has a 4-byte point size; 3 bytes is invalid.
				internal.DNP3G30V3Q0, {0x01, 0x02, 0x03},
			},
			wantErr:      "not a multiple of",
			wantSentinel: internal.ErrDataNotPadded,
		},
		{
			name: "data provided for no-data header",
			headerPairs: [][]byte{
				internal.DNP3ReadClass1, {0x01, 0x02},
			},
			wantErr:      "signal that does not take data",
			wantSentinel: internal.ErrUnexpectedData,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			frame := internal.NewDNP3RequestFrame()

			_, err := internal.MakeDNP3Bytes(&frame, tc.headerPairs...)
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantErr)
			}

			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("error %q does not contain %q", err.Error(), tc.wantErr)
			}

			if !errors.Is(err, tc.wantSentinel) {
				t.Errorf("errors.Is(err, %v) = false, err: %v", tc.wantSentinel, err)
			}
		})
	}
}

func TestMakeDNP3Bytes_TooManyObjects(t *testing.T) {
	t.Parallel()

	frame := internal.NewDNP3RequestFrame()

	// DNP3G30V4Q0 has a 2-byte point size; 256 points (512 bytes) exceeds the 255 object max.
	data := make([]byte, 512)

	_, err := internal.MakeDNP3Bytes(&frame, internal.DNP3G30V4Q0, data)
	if !errors.Is(err, internal.ErrTooManyObjects) {
		t.Errorf("errors.Is(err, internal.ErrTooManyObjects) = false, err: %v", err)
	}
}

func TestSplitDNP3Frames_IncompleteFrame(t *testing.T) {
	t.Parallel()

	singleFrame := makeFrame(t, internal.DNP3ReadClass1, nil)

	_, err := internal.SplitDNP3Frames(singleFrame[:len(singleFrame)-3])
	if !errors.Is(err, internal.ErrIncompleteFrame) {
		t.Errorf("errors.Is(err, internal.ErrIncompleteFrame) = false, err: %v", err)
	}
}

func TestMakeDNP3Bytes_RoundTrip(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name        string
		headerPairs [][]byte
		wantHeaders [][]byte
		wantData    [][]byte
	}{
		{
			name:        "single read-class request",
			headerPairs: [][]byte{internal.DNP3ReadClass1, nil},
			wantHeaders: [][]byte{internal.DNP3ReadClass1},
			wantData:    [][]byte{nil},
		},
		{
			name: "G30V3 with one 4-byte point",
			headerPairs: [][]byte{
				internal.DNP3G30V3Q0, {0x11, 0x22, 0x33, 0x44},
			},
			wantHeaders: [][]byte{internal.DNP3G30V3Q0},
			wantData:    [][]byte{{0x11, 0x22, 0x33, 0x44}},
		},
		{
			name: "G30V3 with two 4-byte points",
			headerPairs: [][]byte{
				internal.DNP3G30V3Q0,
				{0x11, 0x22, 0x33, 0x44, 0x55, 0x66, 0x77, 0x88},
			},
			wantHeaders: [][]byte{internal.DNP3G30V3Q0},
			wantData:    [][]byte{{0x11, 0x22, 0x33, 0x44, 0x55, 0x66, 0x77, 0x88}},
		},
		{
			name: "G30V4 with two 2-byte points",
			headerPairs: [][]byte{
				internal.DNP3G30V4Q0, {0xAA, 0xBB, 0xCC, 0xDD},
			},
			wantHeaders: [][]byte{internal.DNP3G30V4Q0},
			wantData:    [][]byte{{0xAA, 0xBB, 0xCC, 0xDD}},
		},
		{
			name: "all four read-class headers in one frame",
			headerPairs: [][]byte{
				internal.DNP3ReadClass1, nil,
				internal.DNP3ReadClass2, nil,
				internal.DNP3ReadClass3, nil,
				internal.DNP3ReadClass0, nil,
			},
			wantHeaders: [][]byte{
				internal.DNP3ReadClass1,
				internal.DNP3ReadClass2,
				internal.DNP3ReadClass3,
				internal.DNP3ReadClass0,
			},
			wantData: [][]byte{nil, nil, nil, nil},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			frame := internal.NewDNP3ResponseFrame()

			encoded, err := internal.MakeDNP3Bytes(&frame, tc.headerPairs...)
			if err != nil {
				t.Fatalf("MakeDNP3Bytes: %v", err)
			}

			gotHeaders, gotData, err := internal.GetObjectDataFromDNP3Bytes(encoded)
			if err != nil {
				t.Fatalf("GetObjectDataFromDNP3Bytes: %v", err)
			}

			if diff := cmp.Diff(tc.wantHeaders, gotHeaders); diff != "" {
				t.Errorf("headers mismatch (-want +got):\n%s", diff)
			}

			if diff := cmp.Diff(tc.wantData, gotData); diff != "" {
				t.Errorf("data mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestDNP3DecodeErrors verifies upstream and dingopie errors remain matchable after wrapping.
func TestDNP3DecodeErrors(t *testing.T) {
	t.Parallel()

	t.Run("SplitDNP3Frames surfaces layers.ErrDNP3BadLength", func(t *testing.T) {
		t.Parallel()

		// declared length byte (4) is below the minimum allowed.
		_, err := internal.SplitDNP3Frames(
			[]byte{0x05, 0x64, 0x04, 0xC4, 0x01, 0x00, 0x00, 0x04, 0xE9, 0x21},
		)
		if !errors.Is(err, layers.ErrDNP3BadLength) {
			t.Errorf("errors.Is(err, layers.ErrDNP3BadLength) = false, err: %v", err)
		}
	})

	t.Run("GetObjectDataFromDNP3Bytes surfaces layers.ErrDNP3TooShort", func(t *testing.T) {
		t.Parallel()

		_, _, err := internal.GetObjectDataFromDNP3Bytes([]byte{0x05, 0x64})
		if !errors.Is(err, layers.ErrDNP3TooShort) {
			t.Errorf("errors.Is(err, layers.ErrDNP3TooShort) = false, err: %v", err)
		}
	})

	t.Run(
		"GetObjectDataFromDNP3Bytes surfaces ErrUnsupportedObject for unknown headers",
		func(t *testing.T) {
			t.Parallel()

			// Group 1 Variation 2 (Binary Input with status) is decodable by gopacket,
			// but is not one of dingopie's recognized object headers.
			frame := internal.NewDNP3ResponseFrame()
			frame.UserData = []byte{0xC0, 0xC0, 0x81, 0, 0, 0x01, 0x02, 0x00, 0x00, 0x00, 0x81}

			buf := gopacket.NewSerializeBuffer()

			err := frame.SerializeTo(
				buf,
				gopacket.SerializeOptions{FixLengths: true, ComputeChecksums: true},
			)
			if err != nil {
				t.Fatalf("frame.SerializeTo: %v", err)
			}

			_, _, err = internal.GetObjectDataFromDNP3Bytes(buf.Bytes())
			if !errors.Is(err, internal.ErrUnsupportedObject) {
				t.Errorf("errors.Is(err, internal.ErrUnsupportedObject) = false, err: %v", err)
			}
		},
	)

	t.Run(
		"MakeDNP3Bytes surfaces ErrUnsupportedObject for unknown headers",
		func(t *testing.T) {
			t.Parallel()

			frame := internal.NewDNP3RequestFrame()

			_, err := internal.MakeDNP3Bytes(&frame, []byte{0xFF, 0xFF, 0x00}, nil)
			if !errors.Is(err, internal.ErrUnsupportedObject) {
				t.Errorf("errors.Is(err, internal.ErrUnsupportedObject) = false, err: %v", err)
			}
		},
	)
}

// TestSentinelErrors_Internal verifies dingopie's own sentinel errors are matchable with
// errors.Is after being returned/wrapped from their respective functions.
func TestSentinelErrors_Internal(t *testing.T) {
	t.Parallel()

	t.Run("MakeDNP3Bytes odd header/data pairs", func(t *testing.T) {
		t.Parallel()

		frame := internal.NewDNP3RequestFrame()

		_, err := internal.MakeDNP3Bytes(&frame, internal.DNP3ReadClass1)
		if !errors.Is(err, internal.ErrOddHeaderDataPairs) {
			t.Errorf("errors.Is(err, internal.ErrOddHeaderDataPairs) = false, err: %v", err)
		}
	})

	t.Run("MakeDNP3Bytes data for no-data header", func(t *testing.T) {
		t.Parallel()

		frame := internal.NewDNP3RequestFrame()

		_, err := internal.MakeDNP3Bytes(&frame, internal.DNP3ReadClass1, []byte{0x01, 0x02})
		if !errors.Is(err, internal.ErrUnexpectedData) {
			t.Errorf("errors.Is(err, internal.ErrUnexpectedData) = false, err: %v", err)
		}
	})
}

func TestNewDNP3RequestFrame(t *testing.T) {
	t.Parallel()

	frame := internal.NewDNP3RequestFrame()

	if frame.Link.Source != 1 {
		t.Errorf("Source = %d, want 1 (master)", frame.Link.Source)
	}

	if frame.Link.Destination != 1024 {
		t.Errorf("Destination = %d, want 1024 (outstation)", frame.Link.Destination)
	}

	if !frame.Link.Dir {
		t.Error("Direction should be true for request (master->outstation)")
	}

	if frame.Application.Function != layers.DNP3FuncRead {
		t.Errorf("Application function = %v, want Read", frame.Application.Function)
	}
}

func TestNewDNP3ResponseFrame(t *testing.T) {
	t.Parallel()

	frame := internal.NewDNP3ResponseFrame()

	if frame.Link.Source != 1024 {
		t.Errorf("Source = %d, want 1024 (outstation)", frame.Link.Source)
	}

	if frame.Link.Destination != 1 {
		t.Errorf("Destination = %d, want 1 (master)", frame.Link.Destination)
	}

	if frame.Link.Dir {
		t.Error("Direction should be false for response (outstation->master)")
	}

	if frame.Application.Function != layers.DNP3FuncResponse {
		t.Errorf("Application function = %v, want Response", frame.Application.Function)
	}
}

func TestMakeDNP3Bytes_NativeEncoding(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		request  bool
		function layers.DNP3AppFunc
		header   []byte
		data     []byte
	}{
		{"class read", true, layers.DNP3FuncRead, internal.DNP3ReadClass1, nil},
		{
			"analog flags",
			false,
			layers.DNP3FuncResponse,
			internal.DNP3G30V1Q0,
			[]byte{1, 2, 3, 4, 5},
		},
		{"analog 32", false, layers.DNP3FuncResponse, internal.DNP3G30V3Q0, []byte{1, 2, 3, 4}},
		{"analog 16", false, layers.DNP3FuncResponse, internal.DNP3G30V4Q0, []byte{1, 2}},
		{
			"command 32",
			true,
			layers.DNP3FuncDirectOperate,
			internal.DNP3G41V1Q0,
			[]byte{1, 2, 3, 4, 0},
		},
		{"command 16", true, layers.DNP3FuncDirectOperate, internal.DNP3G41V2Q0, []byte{1, 2, 0}},
		{
			"command float bits",
			true,
			layers.DNP3FuncDirectOperate,
			internal.DNP3G41V3Q0,
			[]byte{0xff, 0xff, 0xff, 0xff, 0},
		},
		{
			"no ack",
			true,
			layers.DNP3FuncDirectOperateNR,
			internal.DNP3G41V1Q0,
			[]byte{1, 2, 3, 4, 0},
		},
		{
			"unsolicited",
			false,
			layers.DNP3FuncUnsolicited,
			internal.DNP3G30V3Q0,
			[]byte{1, 2, 3, 4},
		},
		{
			"maximum command",
			true,
			layers.DNP3FuncDirectOperate,
			internal.DNP3G41V1Q0,
			make([]byte, 240),
		},
		{
			"maximum response",
			false,
			layers.DNP3FuncResponse,
			internal.DNP3G30V3Q0,
			make([]byte, 240),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			frame := internal.NewDNP3ResponseFrame()
			if tc.request {
				frame = internal.NewDNP3RequestFrame()
			}

			frame.Application.Function = tc.function
			frame.Transport.Seq = 63
			frame.Application.Control.Seq = 15

			if !tc.request {
				frame.Application.IIN = layers.DNP3IINDeviceRestart | layers.DNP3IINParameterError
			}

			for seq := range uint8(2) {
				wire, err := internal.MakeDNP3Bytes(&frame, tc.header, tc.data)
				if err != nil {
					t.Fatal(err)
				}

				var decoded layers.DNP3

				err = decoded.DecodeFromBytes(wire, gopacket.NilDecodeFeedback)
				if err != nil {
					t.Fatal(err)
				}

				if !decoded.CRCValid() || decoded.LinkIssues != 0 ||
					len(decoded.LayerPayload()) != 0 {
					t.Fatalf(
						"invalid link frame: CRC=%v, issues=%v",
						decoded.CRCValid(),
						decoded.LinkIssues,
					)
				}

				if decoded.Transport.Seq != seq || decoded.Application.Control.Seq != seq {
					t.Fatalf(
						"sequence did not wrap/increment: transport=%v, app=%v",
						decoded.Transport,
						decoded.Application.Control,
					)
				}

				if decoded.Application.Function != tc.function ||
					decoded.Application.IIN != frame.Application.IIN {
					t.Fatalf("application header changed: %v", decoded.Application)
				}

				headers, data, err := internal.GetObjectDataFromDNP3Bytes(wire)
				if err != nil {
					t.Fatal(err)
				}

				if diff := cmp.Diff([][]byte{tc.header}, headers); diff != "" {
					t.Errorf("headers (-want +got):\n%s", diff)
				}

				if diff := cmp.Diff([][]byte{tc.data}, data); diff != "" {
					t.Errorf("data (-want +got):\n%s", diff)
				}
			}
		})
	}
}

func TestMakeDNP3Bytes_RejectsInvalidNativeObjects(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		request bool
		data    []byte
		wantErr error
	}{
		{"read cannot carry values", true, make([]byte, 4), layers.ErrDNP3ObjectSize},
		{"empty start-stop range", false, nil, layers.ErrDNP3BadRange},
		{"more than one link frame", false, make([]byte, 244), layers.ErrDNP3UserDataTooLong},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			frame := internal.NewDNP3ResponseFrame()
			if tc.request {
				frame = internal.NewDNP3RequestFrame()
			}

			_, err := internal.MakeDNP3Bytes(&frame, internal.DNP3G30V3Q0, tc.data)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("got %v, want %v", err, tc.wantErr)
			}
		})
	}
}
