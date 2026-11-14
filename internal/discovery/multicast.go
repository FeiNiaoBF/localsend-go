package discovery

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"sync"

	"golang.org/x/net/ipv4"
)

// multicastTransport owns one UDP socket bound to the multicast port. The
// socket joins the group on every usable interface and is also the source of
// announcements, so unicast fallback responses arrive on the same port.
type multicastTransport struct {
	pc     *ipv4.PacketConn
	udp    *net.UDPConn
	group  *net.UDPAddr
	ifaces []*net.Interface
	log    *slog.Logger

	sendMu sync.Mutex
}

func openMulticast(port uint16, group netip.Addr, log *slog.Logger) (*multicastTransport, error) {
	if port == 0 {
		return nil, fmt.Errorf("multicast port must not be zero")
	}
	if !group.IsValid() || !group.Is4() || !group.IsMulticast() {
		return nil, fmt.Errorf("multicast group %s is not a valid IPv4 multicast address", group)
	}

	listenConfig := net.ListenConfig{Control: reusePortControl}
	packetConn, err := listenConfig.ListenPacket(context.Background(), "udp4", fmt.Sprintf("0.0.0.0:%d", port))
	if err != nil {
		return nil, fmt.Errorf("bind UDP multicast port %d: %w", port, err)
	}
	udpConn, ok := packetConn.(*net.UDPConn)
	if !ok {
		_ = packetConn.Close()
		return nil, fmt.Errorf("unexpected UDP connection type %T", packetConn)
	}
	if err := udpConn.SetReadBuffer(1 << 20); err != nil {
		log.Debug("Could not enlarge UDP receive buffer", "error", err)
	}

	pc := ipv4.NewPacketConn(udpConn)
	if err := pc.SetMulticastTTL(1); err != nil {
		_ = udpConn.Close()
		return nil, fmt.Errorf("set multicast TTL: %w", err)
	}
	// Loopback keeps several LocalSend processes on one host visible to each
	// other. Own messages are filtered by fingerprint.
	if err := pc.SetMulticastLoopback(true); err != nil {
		_ = udpConn.Close()
		return nil, fmt.Errorf("enable multicast loopback: %w", err)
	}

	groupAddr := &net.UDPAddr{IP: group.AsSlice(), Port: int(port)}
	ifaces, err := joinMulticastInterfaces(pc, groupAddr, log)
	if err != nil {
		_ = udpConn.Close()
		return nil, err
	}
	if len(ifaces) == 0 {
		_ = udpConn.Close()
		return nil, fmt.Errorf("no multicast-capable IPv4 interface available for group %s", group)
	}

	return &multicastTransport{
		pc:     pc,
		udp:    udpConn,
		group:  groupAddr,
		ifaces: ifaces,
		log:    log,
	}, nil
}

func joinMulticastInterfaces(pc *ipv4.PacketConn, group *net.UDPAddr, log *slog.Logger) ([]*net.Interface, error) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil, fmt.Errorf("list network interfaces: %w", err)
	}

	var joined []*net.Interface
	var joinErrors []error
	for i := range interfaces {
		ifi := &interfaces[i]
		if ifi.Flags&net.FlagUp == 0 || ifi.Flags&net.FlagMulticast == 0 {
			continue
		}
		if !hasIPv4Address(ifi) {
			continue
		}
		if err := pc.JoinGroup(ifi, group); err != nil {
			joinErrors = append(joinErrors, fmt.Errorf("%s: %w", ifi.Name, err))
			log.Warn("Could not join multicast group", "interface", ifi.Name, "error", err)
			continue
		}
		log.Info("Joined multicast group", "interface", ifi.Name, "group", group.String())
		joined = append(joined, ifi)
	}
	if len(joined) == 0 && len(joinErrors) > 0 {
		return nil, fmt.Errorf("join multicast group: %w", errors.Join(joinErrors...))
	}
	return joined, nil
}

func hasIPv4Address(ifi *net.Interface) bool {
	addresses, err := ifi.Addrs()
	if err != nil {
		return false
	}
	for _, address := range addresses {
		if ipNet, ok := address.(*net.IPNet); ok && ipNet.IP.To4() != nil {
			return true
		}
	}
	return false
}

// Send transmits payload once on every joined interface.
func (m *multicastTransport) Send(payload []byte) error {
	m.sendMu.Lock()
	defer m.sendMu.Unlock()

	var sendErrors []error
	sent := 0
	for _, ifi := range m.ifaces {
		if err := m.pc.SetMulticastInterface(ifi); err != nil {
			sendErrors = append(sendErrors, fmt.Errorf("%s: set interface: %w", ifi.Name, err))
			continue
		}
		if _, err := m.pc.WriteTo(payload, nil, m.group); err != nil {
			sendErrors = append(sendErrors, fmt.Errorf("%s: send: %w", ifi.Name, err))
			continue
		}
		sent++
	}
	if sent == 0 {
		if len(sendErrors) == 0 {
			return fmt.Errorf("no multicast interface available")
		}
		return fmt.Errorf("send multicast announcement: %w", errors.Join(sendErrors...))
	}
	return nil
}

// SendTo transmits a unicast UDP fallback response.
func (m *multicastTransport) SendTo(payload []byte, address *net.UDPAddr) error {
	_, err := m.pc.WriteTo(payload, nil, address)
	return err
}

// ReadFrom reads one datagram. The returned address is the sender's UDP
// address, which carries the source port used for fallback responses.
func (m *multicastTransport) ReadFrom(buffer []byte) (int, *net.UDPAddr, error) {
	n, _, source, err := m.pc.ReadFrom(buffer)
	if err != nil {
		return 0, nil, err
	}
	udpAddress, ok := source.(*net.UDPAddr)
	if !ok {
		return 0, nil, fmt.Errorf("unexpected UDP source type %T", source)
	}
	return n, udpAddress, nil
}

func (m *multicastTransport) Close() error {
	return m.udp.Close()
}
