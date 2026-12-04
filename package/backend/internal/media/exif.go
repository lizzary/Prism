package media

import (
	"bytes"
	"encoding/binary"
	"io"
	"strings"
	"time"

	"github.com/rwcarlsen/goexif/tiff"
)

// jpegEXIF walks only the marker headers, stopping before entropy-coded data.
func jpegEXIF(f io.ReaderAt, size int64) *io.SectionReader {
	for off := int64(2); off+4 <= size; {
		var marker [4]byte
		if _, err := f.ReadAt(marker[:], off); err != nil || marker[0] != 0xff {
			return nil
		}
		if marker[1] == 0xff {
			off++
			continue
		}
		if marker[1] == 0xda || marker[1] == 0xd9 {
			return nil
		}
		n := int64(binary.BigEndian.Uint16(marker[2:]))
		if n < 2 || off+2+n > size {
			return nil
		}
		if marker[1] == 0xe1 && n >= 8 {
			var id [6]byte
			if _, err := f.ReadAt(id[:], off+4); err == nil && string(id[:]) == "Exif\x00\x00" {
				return io.NewSectionReader(f, off+10, n-8)
			}
		}
		off += 2 + n
	}
	return nil
}

type exifFields struct {
	orientation                            int
	date, original, offset, originalOffset string
}

// Read the two relevant IFDs. Maker notes and thumbnail chains may be huge
// or cyclic. Their contents do not contribute to orientation or capture time.
func exifInfo(f *io.SectionReader) (int, time.Time) {
	fields := exifFields{orientation: 1}
	if f == nil {
		return 1, time.Time{}
	}
	var h [8]byte
	if _, err := f.ReadAt(h[:], 0); err != nil {
		return 1, time.Time{}
	}
	if bytes.HasPrefix(h[:], []byte("Exif\x00\x00")) {
		f = io.NewSectionReader(f, 6, f.Size()-6)
		if _, err := f.ReadAt(h[:], 0); err != nil {
			return 1, time.Time{}
		}
	}
	var order binary.ByteOrder
	switch string(h[:2]) {
	case "II":
		order = binary.LittleEndian
	case "MM":
		order = binary.BigEndian
	default:
		return 1, time.Time{}
	}
	if order.Uint16(h[2:4]) != 42 {
		return 1, time.Time{}
	}
	offset := order.Uint32(h[4:8])
	for depth := 0; depth < 2 && offset != 0; depth++ {
		at := int64(offset)
		var n [2]byte
		if _, err := f.ReadAt(n[:], at); err != nil {
			break
		}
		offset = 0
		for i := range int64(order.Uint16(n[:])) {
			pos := at + 2 + i*12
			var entry [12]byte
			if _, err := f.ReadAt(entry[:], pos); err != nil {
				break
			}
			id := order.Uint16(entry[0:2])
			typ := order.Uint16(entry[2:4])
			count := order.Uint32(entry[4:8])
			switch id {
			case 0x8769:
				if typ == 4 && count == 1 {
					offset = order.Uint32(entry[8:12])
				}
				continue
			case 0x0112:
				if typ != 3 || count != 1 {
					continue
				}
			case 0x0132, 0x9003, 0x9010, 0x9011:
				if typ != 2 || count < 1 || count > 64 {
					continue
				}
			default:
				continue
			}
			if _, err := f.Seek(pos, io.SeekStart); err != nil {
				continue
			}
			tag, err := tiff.DecodeTag(f, order)
			if err != nil {
				continue
			}
			if id == 0x0112 {
				fields.orientation, _ = tag.Int(0)
				continue
			}
			s, _ := tag.StringVal()
			switch id {
			case 0x0132:
				fields.date = s
			case 0x9003:
				fields.original = s
			case 0x9010:
				fields.offset = s
			case 0x9011:
				fields.originalOffset = s
			}
		}
	}
	for _, candidate := range [][2]string{{fields.original, fields.originalOffset}, {fields.date, fields.offset}} {
		value := strings.TrimSpace(candidate[0])
		if candidate[1] != "" {
			if t, err := time.Parse("2006:01:02 15:04:05Z07:00", value+candidate[1]); err == nil {
				return fields.orientation, t
			}
		}
		if t, err := time.ParseInLocation("2006:01:02 15:04:05", value, time.Local); err == nil {
			return fields.orientation, t
		}
	}
	return fields.orientation, time.Time{}
}
