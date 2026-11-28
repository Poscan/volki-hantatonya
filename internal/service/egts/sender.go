package egts

import (
	"context"
	"fmt"
	"hash/crc32"
	"net"
	"strconv"
	"time"

	"github.com/rs/zerolog"

	"surgut-transit/internal/model"
	"surgut-transit/internal/service/simulator"
)

type Config struct {
	Enabled        bool          `yaml:"enabled"`
	Address        string        `yaml:"address"`
	TerminalID     uint32        `yaml:"terminal_id"`
	DialTimeout    time.Duration `yaml:"dial_timeout"`
	IOTimeout      time.Duration `yaml:"io_timeout"`
	ReconnectDelay time.Duration `yaml:"reconnect_delay"`
}

func DefaultConfig() Config {
	return Config{TerminalID: 1, DialTimeout: 5 * time.Second, IOTimeout: 5 * time.Second, ReconnectDelay: 5 * time.Second}
}

func (c Config) Validate() error {
	if !c.Enabled {
		return nil
	}
	host, rawPort, err := net.SplitHostPort(c.Address)
	port, portErr := strconv.ParseUint(rawPort, 10, 16)
	if err != nil || host == "" || portErr != nil || port == 0 {
		return fmt.Errorf("egts.address must contain a host and numeric TCP port")
	}
	if c.TerminalID == 0 || c.DialTimeout <= 0 || c.IOTimeout <= 0 || c.ReconnectDelay <= 0 {
		return fmt.Errorf("egts terminal ID and timeouts must be positive")
	}
	return nil
}

type Sender struct {
	cfg Config
	ids map[string]uint32
	log *zerolog.Logger
}

func NewSender(cfg Config, fleet []model.Vehicle, log *zerolog.Logger) (*Sender, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	s := &Sender{cfg: cfg, ids: make(map[string]uint32, len(fleet)), log: log}
	used := make(map[uint32]string, len(fleet))
	for _, bus := range fleet {
		id := crc32.ChecksumIEEE([]byte(bus.ID))
		if id == 0 || bus.ID == "" {
			return nil, fmt.Errorf("invalid EGTS object ID for bus %q", bus.ID)
		}
		if other, exists := used[id]; exists {
			return nil, fmt.Errorf("EGTS object ID collision %d for buses %q and %q", id, other, bus.ID)
		}
		s.ids[bus.ID] = id
		used[id] = bus.ID
	}
	return s, nil
}

// Run owns the connection and consumes the simulator's replaceable, single-slot snapshot feed.
func (s *Sender) Run(ctx context.Context, snapshots <-chan simulator.Snapshot) {
	if !s.cfg.Enabled {
		return
	}
	var current *session
	defer func() {
		if current != nil {
			current.close()
		}
	}()
	for ctx.Err() == nil {
		var snapshot simulator.Snapshot
		select {
		case <-ctx.Done():
			return
		case next, ok := <-snapshots:
			if !ok {
				return
			}
			snapshot = next
		}

		var err error
		if current == nil {
			current, err = s.connect(ctx)
			if err == nil {
				// Authorization may have taken several simulator ticks.
				select {
				case next, ok := <-snapshots:
					if !ok {
						return
					}
					snapshot = next
				default:
				}
			}
		}
		if err == nil && ctx.Err() == nil {
			err = s.sendSnapshot(ctx, current, snapshot)
		}
		if err == nil {
			continue
		}
		if current != nil {
			current.close()
			current = nil
		}
		if ctx.Err() != nil {
			return
		}
		s.log.Warn().Err(err).Str("address", s.cfg.Address).Msg("EGTS exchange failed")
		timer := time.NewTimer(s.cfg.ReconnectDelay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func (s *Sender) connect(ctx context.Context) (*session, error) {
	dialer := net.Dialer{Timeout: s.cfg.DialTimeout}
	conn, err := dialer.DialContext(ctx, "tcp", s.cfg.Address)
	if err != nil {
		return nil, err
	}
	session := &session{conn: conn, timeout: s.cfg.IOTimeout, pid: 1, rn: 1}
	session.stop = context.AfterFunc(ctx, func() { _ = conn.Close() })

	var identity [5]byte // TID followed by zero optional-field flags.
	le.PutUint32(identity[:4], s.cfg.TerminalID)
	data := appendRecord(nil, session.nextRecord(), flagSourceOnDevice, serviceAuth, 0, srTerminalIdentity, identity[:])
	if err := session.exchange(data, map[uint16]bool{1: true}, serviceAuth); err != nil {
		session.close()
		return nil, fmt.Errorf("EGTS authorization: %w", err)
	}
	s.log.Info().Str("address", s.cfg.Address).Uint32("terminal_id", s.cfg.TerminalID).Msg("EGTS session authorized")
	return session, nil
}

func (s *Sender) sendSnapshot(ctx context.Context, conn *session, snapshot simulator.Snapshot) error {
	const batchSize = maxDataSize / positionRecordSize
	data := make([]byte, 0, min(len(snapshot.Vehicles), batchSize)*positionRecordSize)
	pending := make(map[uint16]bool, min(len(snapshot.Vehicles), batchSize))
	for _, bus := range snapshot.Vehicles {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if bus.GPSUnavailable {
			continue
		}
		oid, ok := s.ids[bus.ID]
		if !ok {
			continue
		}
		position, err := encodePosition(bus)
		if err != nil {
			s.log.Warn().Err(err).Str("vehicle_id", bus.ID).Msg("Skipped EGTS GPS fix")
			continue
		}
		rn := conn.nextRecord()
		data = appendRecord(data, rn, flagSourceOnDevice|flagObjectID, serviceTeledata, oid, srPosition, position[:])
		pending[rn] = true
		if len(pending) == batchSize {
			if err := conn.exchange(data, pending, serviceTeledata); err != nil {
				return err
			}
			data = data[:0]
		}
	}
	if len(pending) > 0 {
		return conn.exchange(data, pending, serviceTeledata)
	}
	return nil
}

type session struct {
	conn    net.Conn
	stop    func() bool
	timeout time.Duration
	pid, rn uint16
}

func (s *session) close() {
	s.stop()
	_ = s.conn.Close()
}

func (s *session) nextRecord() uint16 {
	rn := s.rn
	s.rn++
	return rn
}

func (s *session) write(kind byte, data []byte) error {
	pid := s.pid
	s.pid++
	_, err := s.conn.Write(encodePacket(pid, kind, data))
	return err
}

func (s *session) exchange(data []byte, pending map[uint16]bool, service byte) error {
	if err := s.conn.SetDeadline(time.Now().Add(s.timeout)); err != nil {
		return err
	}
	pid := s.pid
	if err := s.write(packetAppData, data); err != nil {
		return err
	}
	transportOK := false
	authorized := service != serviceAuth
	serviceListed, teledataAllowed := false, false
	for !transportOK || len(pending) > 0 || !authorized {
		frame, err := readPacket(s.conn)
		if err != nil {
			return err
		}
		payload := frame.data
		if frame.kind == packetResponse {
			if acknowledged := le.Uint16(payload); acknowledged != pid {
				return fmt.Errorf("EGTS acknowledged packet %d, expected %d", acknowledged, pid)
			}
			switch payload[2] {
			case statusOK:
				transportOK = true
			case statusInProgress:
			default:
				return fmt.Errorf("EGTS rejected packet %d with status %d", pid, payload[2])
			}
			payload = payload[3:]
		}

		reply := le.AppendUint16(nil, frame.id)
		reply = append(reply, statusOK)
		// Build at most one response per inbound application record.
		replies := make(map[uint16]byte)
		var replyOrder []uint16
		var resultErr error
		err = visitRecords(payload, func(sr subrecord) error {
			if sr.kind == srRecordResponse && sr.source == service && sr.recipient == service {
				if len(sr.data) != 3 {
					return fmt.Errorf("invalid EGTS record response length")
				}
				rn := le.Uint16(sr.data)
				if !pending[rn] {
					return fmt.Errorf("unexpected EGTS record acknowledgment %d", rn)
				}
				switch sr.data[2] {
				case statusOK:
					delete(pending, rn)
				case statusInProgress:
				default:
					return fmt.Errorf("EGTS rejected record %d with status %d", rn, sr.data[2])
				}
				return nil
			}
			status := byte(statusUnsupportedType)
			if service == serviceAuth && sr.source == serviceAuth && sr.recipient == serviceAuth {
				switch sr.kind {
				case srServiceInfo:
					if len(sr.data) != 3 {
						return fmt.Errorf("invalid EGTS service info length")
					}
					serviceListed = true
					if sr.data[0] == serviceTeledata {
						teledataAllowed = sr.data[1] == statusOK
					}
					status = statusOK
				case srResultCode:
					if len(sr.data) != 1 {
						return fmt.Errorf("invalid EGTS authorization result length")
					}
					if sr.data[0] == statusOK {
						authorized = true
					} else {
						resultErr = fmt.Errorf("EGTS authorization rejected with status %d", sr.data[0])
					}
					status = statusOK
				case srAuthParams:
					resultErr = fmt.Errorf("EGTS receiver requires extended authorization")
				}
			}
			if frame.kind == packetAppData {
				if previous, exists := replies[sr.recordID]; !exists {
					replyOrder = append(replyOrder, sr.recordID)
					replies[sr.recordID] = status
				} else if previous == statusOK {
					replies[sr.recordID] = status
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
		if frame.kind == packetAppData {
			for _, rn := range replyOrder {
				ack := le.AppendUint16(nil, rn)
				ack = append(ack, replies[rn])
				reply = appendRecord(reply, s.nextRecord(), flagSourceOnDevice, service, 0, srRecordResponse, ack)
			}
			if err := s.write(packetResponse, reply); err != nil {
				return err
			}
		}
		if resultErr != nil {
			return resultErr
		}
	}
	if serviceListed && !teledataAllowed {
		return fmt.Errorf("EGTS receiver did not grant teledata service")
	}
	return nil
}
