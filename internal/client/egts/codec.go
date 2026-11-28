package egts

import (
	"encoding/binary"
	"fmt"
	"io"
	"math"

	vehiclemodel "surgut-transit/internal/model/vehicle"
)

// ГОСТ 33472-2015, приложения А, Б и В.
const (
	headerSize  = 11
	maxDataSize = 65517
	epochUnix   = 1262304000

	packetResponse     = 0
	packetAppData      = 1
	serviceAuth        = 1
	serviceTeledata    = 2
	srRecordResponse   = 0
	srTerminalIdentity = 1
	srAuthParams       = 6
	srServiceInfo      = 8
	srResultCode       = 9
	srPosition         = 16

	flagObjectID          = 1
	flagEventID           = 2
	flagTime              = 4
	flagRecipientOnDevice = 0x40
	flagSourceOnDevice    = 0x80

	statusOK              = 0
	statusInProgress      = 1
	statusUnsupportedType = 133

	positionSize       = 21
	positionRecordSize = 11 + 3 + positionSize
)

var le = binary.LittleEndian

func crc8(data []byte) byte {
	crc := byte(0xff)
	for _, value := range data {
		crc ^= value
		for range 8 {
			high := crc & 0x80
			crc <<= 1
			if high != 0 {
				crc ^= 0x31
			}
		}
	}
	return crc
}

func crc16(data []byte) uint16 {
	crc := uint16(0xffff)
	for _, value := range data {
		crc ^= uint16(value) << 8
		for range 8 {
			high := crc & 0x8000
			crc <<= 1
			if high != 0 {
				crc ^= 0x1021
			}
		}
	}
	return crc
}

func encodePacket(pid uint16, packetType byte, data []byte) []byte {
	header := []byte{1, 0, 0, headerSize, 0}
	header = le.AppendUint16(header, uint16(len(data)))
	header = le.AppendUint16(header, pid)
	header = append(header, packetType)
	frame := append(header, crc8(header))
	frame = append(frame, data...)
	return le.AppendUint16(frame, crc16(data))
}

type packet struct {
	id   uint16
	kind byte
	data []byte
}

func readPacket(r io.Reader) (packet, error) {
	var header [headerSize]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return packet{}, err
	}
	// Only priority bits can be set in the direct, uncompressed, cleartext profile.
	if header[0] != 1 || header[1] != 0 || header[2]&^byte(3) != 0 || header[3] != headerSize || header[4] != 0 {
		return packet{}, fmt.Errorf("unsupported EGTS header")
	}
	if crc8(header[:10]) != header[10] {
		return packet{}, fmt.Errorf("EGTS header CRC mismatch")
	}
	length := int(le.Uint16(header[5:7]))
	if length < 3 || length > maxDataSize {
		return packet{}, fmt.Errorf("invalid EGTS data length %d", length)
	}
	if header[9] != packetResponse && header[9] != packetAppData {
		return packet{}, fmt.Errorf("unsupported EGTS packet type %d", header[9])
	}
	data := make([]byte, length+2)
	if _, err := io.ReadFull(r, data); err != nil {
		return packet{}, err
	}
	if crc16(data[:length]) != le.Uint16(data[length:]) {
		return packet{}, fmt.Errorf("EGTS data CRC mismatch")
	}
	return packet{id: le.Uint16(header[7:9]), kind: header[9], data: data[:length]}, nil
}

func appendRecord(dst []byte, rn uint16, flags, service byte, oid uint32, kind byte, data []byte) []byte {
	dst = le.AppendUint16(dst, uint16(3+len(data)))
	dst = le.AppendUint16(dst, rn)
	dst = append(dst, flags)
	if flags&flagObjectID != 0 {
		dst = le.AppendUint32(dst, oid)
	}
	dst = append(dst, service, service, kind)
	dst = le.AppendUint16(dst, uint16(len(data)))
	return append(dst, data...)
}

type subrecord struct {
	recordID          uint16
	source, recipient byte
	kind              byte
	data              []byte
}

func visitRecords(data []byte, visit func(subrecord) error) error {
	for len(data) > 0 {
		if len(data) < 7 {
			return fmt.Errorf("truncated EGTS record header")
		}
		length, rn, flags := int(le.Uint16(data)), le.Uint16(data[2:]), data[4]
		header := 7
		for _, flag := range []byte{flagObjectID, flagEventID, flagTime} {
			if flags&flag != 0 {
				header += 4
			}
		}
		if length < 3 || header+length > len(data) {
			return fmt.Errorf("invalid EGTS record length %d", length)
		}
		source, recipient := data[header-2], data[header-1]
		rd := data[header : header+length]
		for len(rd) > 0 {
			if len(rd) < 3 {
				return fmt.Errorf("truncated EGTS subrecord header")
			}
			length := int(le.Uint16(rd[1:3]))
			if length > len(rd)-3 {
				return fmt.Errorf("invalid EGTS subrecord length %d", length)
			}
			if err := visit(subrecord{rn, source, recipient, rd[0], rd[3 : 3+length]}); err != nil {
				return err
			}
			rd = rd[3+length:]
		}
		data = data[header+length:]
	}
	return nil
}

func encodePosition(vehicle vehiclemodel.Vehicle) ([positionSize]byte, error) {
	var data [positionSize]byte
	stamp := vehicle.UpdatedAt.Unix() - epochUnix
	lat, lon := vehicle.Position.Lat, vehicle.Position.Lon
	speed := math.Round(vehicle.SpeedMS * 36)
	bearing := vehicle.Bearing
	if stamp < 0 || stamp > math.MaxUint32 ||
		!(math.Abs(lat) <= 90 && math.Abs(lon) <= 180) ||
		!(vehicle.SpeedMS >= 0 && speed <= 0x3fff) ||
		!(bearing >= 0 && bearing <= 360) {
		return data, fmt.Errorf("GPS fix outside EGTS field ranges")
	}
	le.PutUint32(data[0:4], uint32(stamp))
	le.PutUint32(data[4:8], uint32(math.Abs(lat)/90*math.MaxUint32))
	le.PutUint32(data[8:12], uint32(math.Abs(lon)/180*math.MaxUint32))
	flags := byte(1) // VLD, 2D fix in WGS-84
	if vehicle.SpeedMS > 0 {
		flags |= 0x10
	}
	if lat < 0 {
		flags |= 0x20
	}
	if lon < 0 {
		flags |= 0x40
	}
	data[12] = flags
	direction := uint16(math.Round(bearing)) % 360
	le.PutUint16(data[13:15], uint16(speed)|(direction&0x100)<<7)
	data[15] = byte(direction)
	// ODM and DIN are zero. SRC=0 denotes a periodic fix.
	return data, nil
}
