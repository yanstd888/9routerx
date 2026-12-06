// 9RouterX — derived from the work of https://github.com/yanstd888/ — port and
// modifications by the maintainers — https://t.me/aiclub_id
//
// Minimal protobuf wire helpers for the Meta AI WebSocket prompt frame.
// Ported from OmniRoute muse-spark-web/ws-frame.ts (v3.8.55 @ cc595e50, MIT).
//
// The prompt frame is a captured protobuf template (base64-encoded, see
// metaWSHomeTemplateB64 / metaWSChatTemplateB64) that gets mutated at specific
// field paths to inject the conversation id, prompt text, timestamps, and
// message ids. The template is double-wrapped: an outer message (field 1 =
// context proto, field 2 = request proto) with deeply nested fields.
package executor

import (
	"encoding/binary"
	"errors"
	"fmt"
)

const (
	// metaWSPromptFrameType is the WS frame type marker for a chat prompt.
	metaWSPromptFrameType = 0x0d
	// metaWSPromptFrameFlag is the second byte of the message body header.
	metaWSPromptFrameFlag = 0x80
	// metaWSIntroFrameType is the WS frame type for the session intro.
	metaWSIntroFrameType = 0x0f
)

// protoField is one decoded protobuf field: a field number, its wire type,
// and its value (varint as uint64, fixed64/fixed32 as uint64/uint32, or a
// length-delimited byte slice).
type protoField struct {
	number   int
	wireType int
	value    any // uint64, uint32, or []byte
}

// Wire types we support (the captured template uses only these).
const (
	wireVarint  = 0
	wireFixed64 = 1
	wireBytes   = 2
	wireFixed32 = 5
)

var (
	errProtoTruncated = errors.New("meta-ws: protobuf buffer truncated")
	errProtoWireType  = errors.New("meta-ws: unsupported protobuf wire type")
	errProtoDepth     = errors.New("meta-ws: protobuf path too deep")
	errProtoNotBytes  = errors.New("meta-ws: protobuf field is not length-delimited")
)

// protoEncodeVarint encodes v as a protobuf varint (LEB128).
func protoEncodeVarint(v uint64) []byte {
	var out []byte
	for v >= 0x80 {
		out = append(out, byte(v)|0x80)
		v >>= 7
	}
	out = append(out, byte(v))
	return out
}

// protoDecodeVarint decodes a varint starting at offset. Returns the value
// and the offset just past the last byte consumed.
func protoDecodeVarint(data []byte, offset int) (uint64, int, error) {
	var value uint64
	var shift uint
	for {
		if offset >= len(data) {
			return 0, offset, errProtoTruncated
		}
		b := data[offset]
		offset++
		value |= uint64(b&0x7f) << shift
		if b&0x80 == 0 {
			return value, offset, nil
		}
		shift += 7
		if shift >= 64 {
			return 0, offset, errProtoTruncated
		}
	}
}

// protoParseFields decodes all protobuf fields in data. Unknown wire types
// return an error.
func protoParseFields(data []byte) ([]protoField, error) {
	var fields []protoField
	offset := 0
	for offset < len(data) {
		tag, next, err := protoDecodeVarint(data, offset)
		if err != nil {
			return nil, err
		}
		offset = next
		number := int(tag >> 3)
		wireType := int(tag & 0x07)
		switch wireType {
		case wireVarint:
			value, n, err := protoDecodeVarint(data, offset)
			if err != nil {
				return nil, err
			}
			fields = append(fields, protoField{number: number, wireType: wireType, value: value})
			offset = n
		case wireFixed64:
			if offset+8 > len(data) {
				return nil, errProtoTruncated
			}
			value := binary.LittleEndian.Uint64(data[offset:])
			fields = append(fields, protoField{number: number, wireType: wireType, value: value})
			offset += 8
		case wireBytes:
			length, n, err := protoDecodeVarint(data, offset)
			if err != nil {
				return nil, err
			}
			if n+int(length) > len(data) {
				return nil, errProtoTruncated
			}
			buf := make([]byte, length)
			copy(buf, data[n:n+int(length)])
			fields = append(fields, protoField{number: number, wireType: wireType, value: buf})
			offset = n + int(length)
		case wireFixed32:
			if offset+4 > len(data) {
				return nil, errProtoTruncated
			}
			value := binary.LittleEndian.Uint32(data[offset:])
			fields = append(fields, protoField{number: number, wireType: wireType, value: value})
			offset += 4
		default:
			return nil, fmt.Errorf("%w: %d", errProtoWireType, wireType)
		}
	}
	return fields, nil
}

// protoSerializeFields re-encodes fields in order. Field values must match
// their declared wire type.
func protoSerializeFields(fields []protoField) ([]byte, error) {
	var out []byte
	for _, f := range fields {
		tag := protoEncodeVarint(uint64(f.number)<<3 | uint64(f.wireType))
		out = append(out, tag...)
		switch f.wireType {
		case wireVarint:
			v, ok := f.value.(uint64)
			if !ok {
				return nil, fmt.Errorf("%w: field %d varint value is %T", errProtoWireType, f.number, f.value)
			}
			out = append(out, protoEncodeVarint(v)...)
		case wireFixed64:
			v, ok := f.value.(uint64)
			if !ok {
				return nil, fmt.Errorf("%w: field %d fixed64 value is %T", errProtoWireType, f.number, f.value)
			}
			buf := make([]byte, 8)
			binary.LittleEndian.PutUint64(buf, v)
			out = append(out, buf...)
		case wireBytes:
			v, ok := f.value.([]byte)
			if !ok {
				return nil, fmt.Errorf("%w: field %d bytes value is %T", errProtoWireType, f.number, f.value)
			}
			out = append(out, protoEncodeVarint(uint64(len(v)))...)
			out = append(out, v...)
		case wireFixed32:
			v, ok := f.value.(uint32)
			if !ok {
				return nil, fmt.Errorf("%w: field %d fixed32 value is %T", errProtoWireType, f.number, f.value)
			}
			buf := make([]byte, 4)
			binary.LittleEndian.PutUint32(buf, v)
			out = append(out, buf...)
		default:
			return nil, fmt.Errorf("%w: %d", errProtoWireType, f.wireType)
		}
	}
	return out, nil
}

// protoFindField returns the first field with the given number, or nil.
func protoFindField(fields []protoField, number int) *protoField {
	for i := range fields {
		if fields[i].number == number {
			return &fields[i]
		}
	}
	return nil
}

// protoTraverseAndMutate descends through nested length-delimited fields
// along path and applies mutator to the innermost field. Intermediate fields
// must be wire type 2 (bytes); the innermost field is passed to mutator
// regardless of its wire type. Returns true when the path resolved and the
// mutator ran.
func protoTraverseAndMutate(fields []protoField, path []int, mutator func(*protoField) error) (bool, error) {
	if len(path) == 0 {
		return false, nil
	}
	field := protoFindField(fields, path[0])
	if field == nil {
		return false, nil
	}
	if len(path) == 1 {
		if err := mutator(field); err != nil {
			return false, err
		}
		return true, nil
	}
	if field.wireType != wireBytes {
		return false, fmt.Errorf("%w: path segment %d on field %d", errProtoNotBytes, path[0], field.number)
	}
	nested, err := protoParseFields(field.value.([]byte))
	if err != nil {
		return false, err
	}
	matched, err := protoTraverseAndMutate(nested, path[1:], mutator)
	if err != nil {
		return false, err
	}
	if !matched {
		return false, nil
	}
	rebuilt, err := protoSerializeFields(nested)
	if err != nil {
		return false, err
	}
	field.value = rebuilt
	return true, nil
}

// protoSetBytes replaces a field's value with the given bytes, forcing wire
// type 2.
func protoSetBytes(field *protoField, value []byte) error {
	field.wireType = wireBytes
	field.value = append([]byte(nil), value...)
	return nil
}

// protoSetVarint replaces a field's value with a varint, forcing wire type 0.
func protoSetVarint(field *protoField, value uint64) error {
	field.wireType = wireVarint
	field.value = value
	return nil
}
