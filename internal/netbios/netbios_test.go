package netbios

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"net"
	"testing"
	"time"
)

func TestRequest(t *testing.T) {
	p := Request(0xbeef)
	if len(p) != 50 {
		t.Fatalf("request is %d bytes, want 50", len(p))
	}
	if binary.BigEndian.Uint16(p[0:2]) != 0xbeef {
		t.Error("transaction id not set")
	}
	// "*" followed by 15 NULs, first-level encoded.
	want := append([]byte("CK"), bytes.Repeat([]byte("AA"), 15)...)
	if !bytes.Equal(p[13:45], want) {
		t.Errorf("encoded name %q", p[13:45])
	}
	if !bytes.Equal(p[46:50], []byte{0, 0x21, 0, 1}) {
		t.Errorf("question type/class % x", p[46:50])
	}
}

type entry struct {
	name   string
	suffix byte
	group  bool
}

// reply builds a Node Status response like the ones Windows and Samba send.
func reply(txid uint16, names []entry, compressed bool) []byte {
	p := binary.BigEndian.AppendUint16(nil, txid)
	p = append(p, 0x84, 0x00)             // response, authoritative
	p = append(p, 0, 0, 0, 1, 0, 0, 0, 0) // 1 answer
	if compressed {
		p = append(p, 0xc0, 0x0c)
	} else {
		p = append(p, 32)
		p = append(p, encodeName("*")...)
		p = append(p, 0)
	}
	p = append(p, 0, 0x21, 0, 1, 0, 0, 0, 0)
	data := []byte{byte(len(names))}
	for _, n := range names {
		var raw [15]byte
		copy(raw[:], bytes.Repeat([]byte(" "), 15))
		copy(raw[:], n.name)
		data = append(data, raw[:]...)
		data = append(data, n.suffix)
		flags := uint16(0x0400)
		if n.group {
			flags |= 0x8000
		}
		data = binary.BigEndian.AppendUint16(data, flags)
	}
	data = append(data, 0xa0, 0xb1, 0xc2, 0xd3, 0xe4, 0xf5) // unit ID: ignored
	data = append(data, make([]byte, 40)...)
	p = binary.BigEndian.AppendUint16(p, uint16(len(data)))
	return append(p, data...)
}

func TestParse(t *testing.T) {
	tests := []struct {
		name      string
		pkt       []byte
		wantName  string
		wantGroup string
		wantErr   bool
	}{
		{
			name: "windows pc",
			pkt: reply(7, []entry{
				{"DESKTOP-AB12CD", 0x00, false},
				{"WORKGROUP", 0x00, true},
				{"DESKTOP-AB12CD", 0x20, false},
			}, false),
			wantName: "DESKTOP-AB12CD", wantGroup: "WORKGROUP",
		},
		{
			name: "samba nas, compressed name, server entry first",
			pkt: reply(7, []entry{
				{"EXAMPLE-NAS", 0x20, false},
				{"EXAMPLE-NAS", 0x03, false},
				{"HOME", 0x00, true},
				{"HOME", 0x1e, true},
			}, true),
			wantName: "EXAMPLE-NAS", wantGroup: "HOME",
		},
		{
			name:    "group names only",
			pkt:     reply(7, []entry{{"WORKGROUP", 0x00, true}}, false),
			wantErr: true,
		},
		{
			name:     "control characters are dropped",
			pkt:      reply(7, []entry{{"PC\x01\x1b-1", 0x00, false}}, false),
			wantName: "PC-1",
		},
		{name: "truncated", pkt: reply(7, []entry{{"PC", 0x00, false}}, false)[:30], wantErr: true},
		{name: "empty", pkt: nil, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st, err := Parse(tt.pkt, 7)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("want error, got %+v", st)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if st.Name != tt.wantName || st.Workgroup != tt.wantGroup {
				t.Errorf("got %+v", st)
			}
		})
	}
}

func TestParseRejectsOtherTransactions(t *testing.T) {
	_, err := Parse(reply(8, []entry{{"PC", 0x00, false}}, false), 7)
	if !errors.Is(err, errOtherTransaction) {
		t.Errorf("err = %v", err)
	}
}

func TestParseCapsNameCount(t *testing.T) {
	pkt := reply(7, []entry{{"PC", 0x00, false}}, false)
	// Claim 255 names while carrying one: parsing must not overrun.
	off := len(pkt) - (1 + 18 + 6 + 40)
	pkt[off] = 255
	if _, err := Parse(pkt, 7); err != nil {
		t.Fatal(err)
	}
}

// TestQueryLoopback exercises the socket code against a fake responder on
// the loopback interface; nothing leaves this machine.
func TestQueryLoopback(t *testing.T) {
	srv, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	go func() {
		buf := make([]byte, 512)
		n, from, err := srv.ReadFromUDP(buf)
		if err != nil || n < 2 {
			return
		}
		txid := binary.BigEndian.Uint16(buf[:2])
		_, _ = srv.WriteToUDP(reply(txid, []entry{{"EXAMPLE-PC", 0x00, false}}, false), from)
	}()
	st, err := query(context.Background(), net.IPv4(127, 0, 0, 1), srv.LocalAddr().(*net.UDPAddr).Port, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if st.Name != "EXAMPLE-PC" {
		t.Errorf("got %+v", st)
	}
}
