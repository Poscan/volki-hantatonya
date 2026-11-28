package egts

import (
	"bytes"
	"context"
	"encoding/hex"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"surgut-transit/internal/model"
	"surgut-transit/internal/service/simulator"
	"surgut-transit/pkg/geo"
)

// Fixed wire vectors laid out from ГОСТ 33472-2015 tables А.3, А.5, Б.2,
// В.1 and В.5, with CRCs calculated by scripts/egts_receiver.py (polynomial
// division for HCS and Python binascii.crc_hqx for SFRCS).
const (
	identity           = "0100000b000f00010001060800010080010101050001000000000cb5"
	authAck            = "0100000b0010000100002e0100000600010040010100030001000085ec"
	authResult         = "0100000b000b00020001d3040002004001010901000075b5"
	authResultAck      = "0100000b001000020000e40200000600020080010100030002000009c5"
	fix                = "0100000b00230003000153180003008168746c9b02021015003c000000ffffff7fffffff7f7168812c00000000000fd2"
	fixAck             = "0100000b001000030000a203000006000300400202000300030000c872"
	fixTransportAck    = "0100000b0003000300009a030000cc95"
	fixServiceAck      = "0100000b000d00040001fe0600030040020200030003000083d8"
	fixServiceAckReply = "0100000b000300040000790400005c10"
)

func TestCRCCheckValues(t *testing.T) {
	payload := []byte("123456789")
	if v := crc8(payload); v != 0xf7 {
		t.Errorf("CRC-8 = %#x, want 0xf7", v)
	}
	if v := crc16(payload); v != 0x29b1 {
		t.Errorf("CRC-16 = %#x, want 0x29b1", v)
	}
}

func TestReadPacketInvalid(t *testing.T) {
	original := wire(t, fixAck)
	for _, tc := range []struct {
		name string
		at   int
		want string
	}{
		{"header encoding", 4, "unsupported EGTS header"},
		{"header CRC", 10, "header CRC mismatch"},
		{"data CRC", 13, "data CRC mismatch"},
		{"truncation", -1, "unexpected EOF"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			packet := bytes.Clone(original)
			if tc.at < 0 {
				packet = packet[:len(packet)-1]
			} else {
				packet[tc.at] ^= 1
			}
			_, err := readPacket(bytes.NewReader(packet))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
}

func TestExchangeAcknowledgments(t *testing.T) {
	for _, tc := range []struct {
		name, reply, want string
	}{
		{"combined", fixAck, ""},
		{"wrong PID", "0100000b001000030000a204000006000300400202000300030000571a", "acknowledged packet 4"},
		{"wrong RN", "0100000b001000030000a20300000600030040020200030004000058f7", "unexpected EGTS record acknowledgment 4"},
		{"transport failure", "0100000b001000030000a203008b060003004002020003000300007e43", "rejected packet 3"},
		{"record failure", "0100000b001000030000a20300000600030040020200030003009233d1", "rejected record 3"},
		{"subrecord bounds", "0100000b001000030000a2030000060003004002020004000300001c15", "invalid EGTS subrecord length"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, server := net.Pipe()
			defer client.Close()
			defer server.Close()
			conn := &session{conn: client, pid: 3, timeout: time.Second}
			original := wire(t, fix)
			reply := wire(t, tc.reply)
			request := make(chan []byte, 1)
			go func() {
				buf := make([]byte, len(original))
				_, _ = io.ReadFull(server, buf)
				request <- buf
				_, _ = server.Write(reply)
			}()
			err := conn.exchange(original[11:len(original)-2], map[uint16]bool{3: true}, serviceTeledata)
			if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
			if got := <-request; !bytes.Equal(got, original) {
				t.Fatalf("sent %x, want %x", got, original)
			}
		})
	}
}

func TestSenderLoopback(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if err := listener.(*net.TCPListener).SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}

	cfg := DefaultConfig()
	cfg.Enabled, cfg.Address = true, listener.Addr().String()
	cfg.DialTimeout, cfg.IOTimeout, cfg.ReconnectDelay = time.Second, time.Second, 15*time.Millisecond
	bus := model.Vehicle{
		ID: "route-b1", Position: geo.Point{Lat: -45, Lon: -90}, SpeedMS: 10, Bearing: 300,
		UpdatedAt: time.Date(2010, 1, 1, 0, 1, 0, 0, time.UTC),
	}
	log := zerolog.Nop()
	sender, err := NewSender(cfg, []model.Vehicle{bus}, &log)
	if err != nil {
		t.Fatal(err)
	}

	snapshots := make(chan simulator.Snapshot, 1)
	snapshots <- simulator.Snapshot{Vehicles: []model.Vehicle{bus}}
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		sender.Run(ctx, snapshots)
	}()
	defer stop()

	first := accept(t, listener)
	defer first.Close()
	awaitWire(t, first, identity)
	// Do not acknowledge the first authorization. The I/O deadline must close the connection.
	if _, err := first.Read(make([]byte, 1)); err != io.EOF {
		t.Fatalf("authorization timeout did not close connection: %v", err)
	}
	stale := bus
	stale.GPSUnavailable = true
	// A fresh-looking timestamp with the GPS gap flag must not produce a record.
	stale.UpdatedAt = bus.UpdatedAt.Add(time.Second)
	snapshots <- simulator.Snapshot{Vehicles: []model.Vehicle{stale, bus}}

	second := accept(t, listener)
	defer second.Close()
	awaitWire(t, second, identity)
	// Split the ACK inside the header and put the end and next frame in the same write.
	ack := wire(t, authAck)
	writeWire(t, second, ack[:4])
	writeWire(t, second, append(bytes.Clone(ack[4:]), wire(t, authResult)...))
	awaitWire(t, second, authResultAck)
	awaitWire(t, second, fix)
	writeWire(t, second, wire(t, fixTransportAck))
	writeWire(t, second, wire(t, fixServiceAck))
	awaitWire(t, second, fixServiceAckReply)

	// Cancel while the next fix is waiting for an ACK.
	snapshots <- simulator.Snapshot{Vehicles: []model.Vehicle{bus}}
	if _, err := io.ReadFull(second, make([]byte, len(wire(t, fix)))); err != nil {
		t.Fatal(err)
	}
	stop()
	select {
	case <-done:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("sender did not interrupt I/O after cancellation")
	}
	if _, err := second.Read(make([]byte, 1)); err != io.EOF {
		t.Fatalf("cancel did not close connection: %v", err)
	}
}

func wire(t *testing.T, fixture string) []byte {
	t.Helper()
	data, err := hex.DecodeString(fixture)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func accept(t *testing.T, listener net.Listener) net.Conn {
	t.Helper()
	conn, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	if err := conn.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		conn.Close()
		t.Fatal(err)
	}
	return conn
}

func awaitWire(t *testing.T, conn net.Conn, fixture string) {
	t.Helper()
	want := wire(t, fixture)
	got := make([]byte, len(want))
	if _, err := io.ReadFull(conn, got); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("sent %x\nwant %x", got, want)
	}
}

func writeWire(t *testing.T, conn net.Conn, data []byte) {
	t.Helper()
	if _, err := conn.Write(data); err != nil {
		t.Fatal(err)
	}
}
