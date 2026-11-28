#!/usr/bin/env python3
"""Loopback receiver for the simulator's EGTS v01 profile (Python standard library)."""

import argparse
import binascii
import datetime as dt
import json
import socket
import struct
import sys


def crc8(header):
    # Divide the message polynomial by x^8 + x^5 + x^4 + 1.
    dividend = int.from_bytes(header, "big") << 8
    dividend ^= 0xFF << (8 * len(header))
    for bit in range(dividend.bit_length() - 1, 7, -1):
        if dividend & (1 << bit):
            dividend ^= 0x131 << (bit - 8)
    return dividend


def require(condition, description):
    if not condition:
        raise ValueError(description)


def read_exact(stream, size):
    data = stream.read(size)
    if len(data) != size:
        raise EOFError
    return data


def read_frame(stream):
    header = read_exact(stream, 11)
    require(header[:5] == bytes.fromhex("01 00 00 0b 00"), "unexpected header format")
    require(crc8(header[:10]) == header[10], "header CRC mismatch")
    length, pid, kind = struct.unpack_from("<HHB", header, 5)
    require(3 <= length <= 65517 and kind in (0, 1), "invalid packet size or type")
    body = read_exact(stream, length)
    require(read_exact(stream, 2) == struct.pack("<H", binascii.crc_hqx(body, 0xFFFF)), "data CRC mismatch")
    return pid, kind, body


def frame(pid, kind, body):
    header = struct.pack("<5BHHB", 1, 0, 0, 11, 0, len(body), pid, kind)
    return header + bytes([crc8(header)]) + body + struct.pack("<H", binascii.crc_hqx(body, 0xFFFF))


def terminal_records(body, service, flags, subtype):
    while body:
        length, rn, actual_flags = struct.unpack_from("<HHB", body)
        require(actual_flags == flags, "unexpected service record flags")
        offset = 5
        oid = None
        if flags & 1:
            oid, = struct.unpack_from("<I", body, offset)
            offset += 4
        source, recipient, kind, size = struct.unpack_from("<BBBH", body, offset)
        require((source, recipient, kind) == (service, service, subtype), "unexpected service or subrecord")
        require(length == size + 3, "invalid record length")
        start = offset + 5
        require(start + size <= len(body), "truncated subrecord")
        yield rn, oid, body[start:start + size]
        body = body[start + size:]


def server_record(rn, service, subtype, data):
    return struct.pack("<HHBBBBH", len(data) + 3, rn, 0x40, service, service, subtype, len(data)) + data


def record_ack(rn, service, confirmed):
    return server_record(rn, service, 0, struct.pack("<HB", confirmed, 0))


def decode_position(oid, data):
    ntm, lat, lon, flags, speed, direction = struct.unpack_from("<IIIBHB", data)
    require(oid and len(data) == 21 and flags & ~0x71 == 0 and flags & 1, "invalid GPS fix")
    require(not speed & 0x4000 and data[19:] == b"\0\0", "unexpected input flags or source")
    course = ((speed >> 15) << 8) + direction
    require(course < 360, "course out of range")
    return {
        "oid": oid,
        "time": dt.datetime.fromtimestamp(1262304000 + ntm, dt.timezone.utc).isoformat(),
        "lat": lat * (-90 if flags & 0x20 else 90) / 0xFFFFFFFF,
        "lon": lon * (-180 if flags & 0x40 else 180) / 0xFFFFFFFF,
        "speed_kmh": (speed & 0x3FFF) / 10,
        "course": course,
    }


def receive(conn):
    with conn.makefile("rb") as stream:
        pid, kind, body = read_frame(stream)
        require((pid, kind) == (1, 1), "expected terminal identification")
        (rn, _, identity), = terminal_records(body, 1, 0x80, 1)
        tid, flags = struct.unpack("<IB", identity)
        require(tid and not flags, "unexpected terminal identification")
        conn.sendall(frame(1, 0, struct.pack("<HB", pid, 0) + record_ack(1, 1, rn)))
        conn.sendall(frame(2, 1, server_record(2, 1, 9, b"\0")))
        pid, kind, body = read_frame(stream)
        require((pid, kind) == (2, 0) and body[:3] == b"\x02\0\0", "missing result packet ACK")
        (_, _, ack), = terminal_records(body[3:], 1, 0x80, 0)
        require(ack == b"\x02\0\0", "missing result record ACK")
        print(json.dumps({"terminal_id": tid, "authorized": True}), flush=True)

        server_id = 3
        record_id = 3
        while True:
            pid, kind, body = read_frame(stream)
            require(kind == 1, "expected telemetry")
            response = bytearray(struct.pack("<HB", pid, 0))
            fixes = []
            for rn, oid, data in terminal_records(body, 2, 0x81, 16):
                fixes.append(decode_position(oid, data))
                response.extend(record_ack(record_id, 2, rn))
                record_id = (record_id + 1) % 65536
            conn.sendall(frame(server_id, 0, response))
            server_id = (server_id + 1) % 65536
            print(json.dumps({"packet_id": pid, "fixes": fixes}), flush=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--port", type=int, default=18186)
    args = parser.parse_args()
    with socket.create_server(("127.0.0.1", args.port)) as listener:
        print(f"Listening on 127.0.0.1:{listener.getsockname()[1]}", file=sys.stderr, flush=True)
        while True:
            conn, _ = listener.accept()
            with conn:
                try:
                    receive(conn)
                except EOFError:
                    pass
                except (OSError, ValueError, struct.error) as exc:
                    print(f"EGTS receiver: {exc}", file=sys.stderr, flush=True)


if __name__ == "__main__":
    try:
        main()
    except KeyboardInterrupt:
        pass
