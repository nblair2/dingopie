package internal

import (
	"errors"
	"fmt"
	"math/rand"

	"github.com/gopacket/gopacket"
	"github.com/gopacket/gopacket/layers"
)

const (
	dnp3MasterAddress     uint16 = 1
	dnp3OutstationAddress uint16 = 1024
)

var (
	// ErrCRCMismatch indicates a DNP3 link header or user-data block has an invalid CRC.
	ErrCRCMismatch = errors.New("DNP3 CRC mismatch")
	// ErrUnsupportedObject indicates an object header is not supported by dingopie.
	ErrUnsupportedObject = errors.New("unsupported DNP3 object header")
	// ErrOddHeaderDataPairs indicates MakeDNP3Bytes was called with an odd number of
	// header/data arguments, which cannot be split into header/data pairs.
	ErrOddHeaderDataPairs = errors.New("data slices must be in pairs of header and data")
	// ErrUnsupportedQualifier indicates a DNP3 object header requests a Qualifier Field
	// other than 0 (packed without prefix, 1-octet start and stop indices), which is the
	// only qualifier field dingopie currently supports for encoding.
	ErrUnsupportedQualifier = errors.New("only Qualifier Field 0 is supported")
	// ErrUnexpectedData indicates data was provided for a DNP3 object header that does not
	// take data (eg: a class read header).
	ErrUnexpectedData = errors.New("data provided for signal that does not take data")
	// ErrIncompleteFrame indicates trailing bytes remained after parsing all complete DNP3
	// frames out of a buffer.
	ErrIncompleteFrame = errors.New("incomplete DNP3 frame")
	// ErrDataNotPadded indicates data intended for a DNP3 object is not a multiple of that
	// object's point size.
	ErrDataNotPadded = errors.New("data length not padded to point size")
	// ErrTooManyObjects indicates data would encode to more than 255 DNP3 objects, which
	// exceeds the 1-octet start/stop index range supported by Qualifier Field 0.
	ErrTooManyObjects = errors.New("data results in too many objects, exceeds max of 255")
)

var (
	// DNP3ReadClass1 object header - 3 bytes, no data.
	DNP3ReadClass1 = []byte{
		0x3C, 0x02, 0x06, // class 1
	}

	// DNP3ReadClass2 object header - 3 bytes, no data.
	DNP3ReadClass2 = []byte{
		0x3C, 0x03, 0x06, // class 2
	}

	// DNP3ReadClass3 object header - 3 bytes, no data.
	DNP3ReadClass3 = []byte{
		0x3C, 0x04, 0x06, // class 3
	}

	// DNP3ReadClass0 object header - 3 bytes, no data.
	DNP3ReadClass0 = []byte{
		0x3C, 0x01, 0x06, // class 0
	}

	// DNP3ReadClass123 object header - 9 bytes, no data.
	DNP3ReadClass123 = [][]byte{
		DNP3ReadClass1,
		DNP3ReadClass2,
		DNP3ReadClass3,
	}

	// DNP3ReadClass1230 object header - 12 bytes, no data.
	DNP3ReadClass1230 = [][]byte{
		DNP3ReadClass1,
		DNP3ReadClass2,
		DNP3ReadClass3,
		DNP3ReadClass0,
	}

	// DNP3G30V1Q0 object header G30, V1, QF 0 - Analog Input 32 bit with flag.
	DNP3G30V1Q0 = []byte{
		0x1E, // Group 30
		0x01, // Variation 1
		0x00, // Qualifier Fields 0: packed without prefix, 1-octet start and stop indices
		// Start Index
		// Stop Index
		// n * (1 byte flag + 4 bytes of data)
	}

	// DNP3G30V3Q0 object header G30, V3, QF 0 - Analog Input 32 bit without flag.
	DNP3G30V3Q0 = []byte{
		0x1E, // Group 30
		0x03, // Variation 3
		0x00, // Qualifier Fields 0: packed without prefix, 1-octet start and stop indices
		// Start Index
		// Stop Index
		// n * 4 bytes of data
	}

	// DNP3G30V4Q0 object header G30, V4, QF 0 - Analog Input 16 bit without flag.
	DNP3G30V4Q0 = []byte{
		0x1E, // Group 30
		0x04, // Variation 4
		0x00, // Qualifier Fields 0: packed without prefix, 1-octet start and stop indices
		// Start Index
		// Stop Index
		// n * 2 bytes of data
	}

	// DNP3G41V1Q0 object header G41, V1, QF 0 - Analog Output Command 32 bit with command status.
	DNP3G41V1Q0 = []byte{
		0x29, // Group 41
		0x01, // Variation 1
		0x00, // Qualifier Fields 0: packed without prefix, 1-octet start and stop indices
		// Start Index
		// Stop Index
		// n * (4 bytes of data + 1 byte command status)
	}

	// DNP3G41V2Q0 object header G41, V2, QF 0 - Analog Output Command 16 bit with command status.
	DNP3G41V2Q0 = []byte{
		0x29, // Group 41
		0x02, // Variation 2
		0x00, // Qualifier Fields 0: packed without prefix, 1-octet start and stop indices
		// Start Index
		// Stop Index
		// n * (2 bytes of data + 1 byte command status)
	}

	// DNP3G41V3Q0 object header G41, V3, QF 0 - Analog Output Command single precision float with command status.
	DNP3G41V3Q0 = []byte{
		0x29, // Group 41
		0x03, // Variation 3
		0x00, // Qualifier Fields 0: packed without prefix, 1-octet start and stop indices
		// Start Index
		// Stop Index
		// n * (4 bytes of data + 1 byte command status)
	}

	// DNP3G0V0QFA object header G0, V0, QFA - Invalid object.
	DNP3G0V0QFA = []byte{
		0x00, // Group 0
		0x00, // Variation 0
		0xFA, // Qualifier Fields F: reserved, range spec A reserved
	}

	// DNP3G0V0QFC object header G0, V0, QFC - Invalid object.
	DNP3G0V0QFC = []byte{
		0x00, // Group 0
		0x00, // Variation 0
		0xFC, // Qualifier Fields F: reserved, range spec C reserved
	}

	// DNP3G0V0QFD object header G0, V0, QFD - Invalid object.
	DNP3G0V0QFD = []byte{
		0x00, // Group 0
		0x00, // Variation 0
		0xFD, // Qualifier Fields F: reserved, range spec D reserved
	}
)

var pointSizeMap = map[string]int{
	string(DNP3ReadClass1): 0,
	string(DNP3ReadClass2): 0,
	string(DNP3ReadClass3): 0,
	string(DNP3ReadClass0): 0,
	string(DNP3G30V4Q0):    2,
	string(DNP3G30V3Q0):    4,
	string(DNP3G30V1Q0):    5, // 4 bytes data + 1 byte flag
	string(DNP3G41V2Q0):    3, // 2 bytes data + 1 byte command status
	string(DNP3G41V1Q0):    5,
	string(DNP3G41V3Q0):    5,
}

//nolint:exhaustruct_v5 // Use defaults, many fields set later
func newDNP3Frame(request bool, src, dst uint16) layers.DNP3 {
	frame := layers.DNP3{
		Link: layers.DNP3Link{
			Source:      src,
			Destination: dst,
			Dir:         request,
			Primary:     true,
			Function:    layers.DNP3LinkUnconfirmedData,
		},
		Transport: layers.DNP3Transport{
			FIN: true,
			FIR: true,
			//nolint:gosec // G404: not cryptographically relevant, G115: clamped
			Seq: uint8(rand.Intn(63)),
		},
		Application: &layers.DNP3Application{
			Control: layers.DNP3AppControl{
				FIR: true,
				FIN: true,
				//nolint:gosec // G404: not cryptographically relevant, G115: clamped
				Seq: uint8(rand.Intn(15)),
			},
			Function: layers.DNP3FuncRead,
		},
	}
	if !request {
		frame.Application.Function = layers.DNP3FuncResponse
	}

	return frame
}

// NewDNP3RequestFrame creates DNP3 request (master to outstation) frame. Defaults to Data Link Function Code
// Uncomfirmed User Data, Application Function Code Read.
func NewDNP3RequestFrame() layers.DNP3 {
	return newDNP3Frame(true, dnp3MasterAddress, dnp3OutstationAddress)
}

// NewDNP3ResponseFrame creates DNP3 response (outstation to master) frame. Defaults to Data Link Function Code
// Uncomfirmed User Data, Application Function Code Response.
func NewDNP3ResponseFrame() layers.DNP3 {
	return newDNP3Frame(false, dnp3OutstationAddress, dnp3MasterAddress)
}

// GetObjectDataFromDNP3Bytes helps parse raw DNP3 frames into pairs of object headers and the associated data.
// The headers and data are returned as slices of byte slices, where each index corresponds to a header-data pair.
// This is the opposite of MakeDNP3Bytes.
func GetObjectDataFromDNP3Bytes(inData []byte) ([][]byte, [][]byte, error) {
	var headers, data [][]byte

	var frame layers.DNP3

	err := frame.DecodeFromBytes(inData, gopacket.NilDecodeFeedback)
	if err != nil {
		return headers, data, fmt.Errorf("error parsing DNP3 frame from bytes: %w", err)
	}

	if !frame.CRCValid() {
		return headers, data, ErrCRCMismatch
	}

	if frame.Application == nil || !frame.Transport.FIR || !frame.Transport.FIN {
		return headers, data, ErrIncompleteFrame
	}

	for _, obj := range frame.Application.Objects {
		header := []byte{byte(obj.Group), obj.Variation, obj.Qualifier}
		if _, ok := pointSizeMap[string(header)]; !ok || obj.State != layers.DNP3HeaderDecoded {
			return headers, data, fmt.Errorf("%w: %v", ErrUnsupportedObject, header)
		}

		headers = append(headers, header)
		data = append(data, obj.Data)
	}

	if len(frame.Application.Unparsed) > 0 {
		return headers, data, ErrUnsupportedObject
	}

	return headers, data, nil
}

// SplitDNP3Frames takes in a byte slice of an arbitrary number of concatenated DNP3 frames and splits them into
// individual frames, returned as a slice of byte slices.
// This solves the problem of reading from a socket and getting multiple frames at once.
func SplitDNP3Frames(data []byte) ([][]byte, error) {
	var frames [][]byte

	for len(data) > 0 {
		var frame layers.DNP3

		err := frame.DecodeFromBytes(data, gopacket.NilDecodeFeedback)
		if errors.Is(err, layers.ErrDNP3TooShort) || errors.Is(err, layers.ErrDNP3Truncated) {
			return nil, fmt.Errorf("%w: %d trailing bytes", ErrIncompleteFrame, len(data))
		} else if err != nil {
			return nil, fmt.Errorf("error parsing DNP3 frames: %w", err)
		}

		if !frame.CRCValid() {
			return nil, ErrCRCMismatch
		}

		frames = append(frames, frame.LayerContents())
		data = frame.LayerPayload()
	}

	return frames, nil
}

// MakeDNP3Bytes helps create raw DNP3 frames from a 'base' frame and pairs of object headers and data. The base frame
// should be a layers.DNP3. Sequence numbers will be incremented. Headers must be byte slices that already exist in
// pointSizeMap. Data slices must have a length that is a multiple of the point size for the corresponding header (as
// defined in pointSizeMap). Currently, only Qualifier Field 0 (packed without prefix, 1-octet start and stop indices)
// is supported. Start index is randomly chosen, and stop is calculated based on data length.
func MakeDNP3Bytes(frame *layers.DNP3, headerDataPairs ...[]byte) ([]byte, error) {
	var objects []layers.DNP3ObjectHeader

	if len(headerDataPairs)%2 != 0 {
		return nil, ErrOddHeaderDataPairs
	}

	for i := 0; i < len(headerDataPairs); i += 2 {
		obj, err := newDNP3Object(headerDataPairs[i], headerDataPairs[i+1])
		if err != nil {
			return nil, err
		}

		objects = append(objects, obj)
	}

	incrementDNP3Sequence(frame)
	frame.Application.Objects = objects
	frame.Application.Unparsed = nil

	appBytes, err := frame.Application.AppendTo(nil)
	if err != nil {
		return nil, fmt.Errorf("error encoding DNP3 application: %w", err)
	}

	// SerializeTo reads UserData, not Application, and replaces the transport octet.
	frame.UserData = append([]byte{0}, appBytes...)

	buf := gopacket.NewSerializeBuffer()

	err = frame.SerializeTo(
		buf,
		gopacket.SerializeOptions{FixLengths: true, ComputeChecksums: true},
	)
	if err != nil {
		return nil, fmt.Errorf("error converting DNP3 frame to bytes: %w", err)
	}

	return buf.Bytes(), nil
}

func newDNP3Object(header, data []byte) (layers.DNP3ObjectHeader, error) {
	var obj layers.DNP3ObjectHeader

	pointSize, ok := pointSizeMap[string(header)]
	if !ok {
		return obj, fmt.Errorf("unknown object header %v: %w", header, ErrUnsupportedObject)
	}

	obj.Group = layers.DNP3Group(header[0])
	obj.Variation = header[1]
	obj.Qualifier = header[2]
	obj.Range = layers.DNP3RangeCode(header[2])

	if pointSize == 0 {
		if len(data) > 0 {
			return obj, ErrUnexpectedData
		}

		return obj, nil
	}

	if header[2] != 0x00 {
		return obj, ErrUnsupportedQualifier
	}

	start, end, err := calculateStartEndIndices(data, pointSize)
	if err != nil {
		return obj, fmt.Errorf("error calculating start and end indices: %w", err)
	}

	obj.Start, obj.Stop = uint32(start), uint32(end)
	obj.Objects = make([]layers.DNP3Object, 0, len(data)/pointSize)

	for off := 0; off < len(data); off += pointSize {
		obj.Objects = append(obj.Objects, layers.DNP3Object{
			//nolint:gosec // G115: bounded by the 1-octet index range
			Index: uint32(int(start) + off/pointSize),
			Data:  data[off : off+pointSize],
		})
	}

	return obj, nil
}

func calculateStartEndIndices(data []byte, pointSize int) (byte, byte, error) {
	if len(data)%pointSize != 0 {
		return 0, 0, fmt.Errorf(
			"%w: data length %d not a multiple of %d",
			ErrDataNotPadded,
			len(data),
			pointSize,
		)
	}

	size := len(data) / pointSize
	if size > 255 {
		return 0, 0, fmt.Errorf(
			"%w: data length %d results in %d objects",
			ErrTooManyObjects,
			len(data),
			size,
		)
	}
	//nolint:gosec // G404: Just need a random number, not cryptographically relevant
	start := rand.Intn(256 - size)
	end := start + size - 1

	//nolint:gosec // G115: clamped above
	return byte(start), byte(end), nil
}

func incrementDNP3Sequence(frame *layers.DNP3) {
	frame.Transport.Seq = (frame.Transport.Seq + 1) % 64
	frame.Application.Control.Seq = (frame.Application.Control.Seq + 1) % 16
}
