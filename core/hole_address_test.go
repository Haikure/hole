package core

import (
	"net"
	"net/netip"
	"testing"
)

func TestHoleObservedAddressNegotiation(t *testing.T) {
	for _, address := range []string{"203.0.113.8:54321", "[2001:db8::8]:54321"} {
		for _, request := range []bool{false, true} {
			t.Run(address+map[bool]string{false: "/legacy", true: "/observed"}[request], func(t *testing.T) {
				f, _, auth := routeOnlyFixture(t)
				f.control = make(chan *holeFrame, 1)
				source := netip.MustParseAddrPort(address)
				frame := &holeFrame{address: source, n: holeHeader}
				if request {
					frame.data[holeHeader] = holeObserveAddress
					frame.n++
				}
				auth.sign(frame.data[:frame.n], holeRegister, 0, 1)
				if !f.route(frame) {
					t.Fatal("register rejected")
				}
				challenge := <-f.control
				if challenge.n != holeHeader+16 || !auth.valid(challenge.data[:challenge.n]) {
					t.Fatal("challenge format or authentication changed")
				}
				auth.sign(challenge.data[:challenge.n], holeConfirm, 0, 2)
				if !f.route(challenge) {
					t.Fatal("confirm rejected")
				}
				ack := <-f.control
				want := ""
				if request {
					want = address
				}
				if string(ack.data[holeHeader:ack.n]) != want || !auth.valid(ack.data[:ack.n]) {
					t.Fatal("ACK did not return the signed source address, or changed the legacy ACK")
				}
				path := &holeClientPath{side: 0, remote: net.UDPAddrFromAddrPort(source)}
				if !path.acceptAck(ack.data[:ack.n]) || path.localObservation() != want {
					t.Fatal("client lost the relay observation")
				}
				if path.acceptAck(ack.data[:ack.n]) {
					t.Fatal("ACK replay accepted")
				}
				// A new client still connects to an old relay returning an empty
				// ACK, and clears an observation left from an earlier registration.
				auth.sign(ack.data[:holeHeader], holeAck, 0, 3)
				if !path.acceptAck(ack.data[:holeHeader]) || path.localObservation() != "" {
					t.Fatal("legacy relay ACK rejected or left a stale address")
				}
			})
		}
	}
}
