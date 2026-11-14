package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"localsend-go/internal/discovery"
	v2 "localsend-go/internal/protocol/v2"
)

func main() {
	os.Exit(run())
}

func run() int {
	defaultAlias, err := os.Hostname()
	if err != nil || defaultAlias == "" {
		defaultAlias = "localsend-go"
	}
	defaultIdentityDir, err := defaultIdentityDirectory()
	if err != nil {
		fmt.Fprintf(os.Stderr, "cannot determine identity directory: %v\n", err)
		return 1
	}

	var (
		alias            = flag.String("alias", defaultAlias, "display name announced to other devices")
		deviceModel      = flag.String("device-model", "", "optional device model shown to other devices")
		deviceType       = flag.String("device-type", "headless", "mobile | desktop | web | headless | server")
		port             = flag.Int("port", v2.DefaultPort, "HTTP(S) register server port")
		multicastAddress = flag.String("multicast", v2.DefaultMulticastAddress, "IPv4 multicast group and port used for discovery")
		https            = flag.Bool("https", true, "serve HTTPS and announce the https protocol")
		identityDir      = flag.String("identity", defaultIdentityDir, "directory for cert.pem and key.pem")
		registerTimeout  = flag.Duration("register-timeout", 2*time.Second, "timeout for each outgoing register request")
		announceInterval = flag.Duration("announce-interval", 0, "repeat announcements at this interval; 0 announces once at startup")
		jsonOutput       = flag.Bool("json", false, "print one JSON object per device event")
		debug            = flag.Bool("debug", false, "enable debug logging")
	)
	flag.Parse()

	level := slog.LevelInfo
	if *debug {
		level = slog.LevelDebug
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))

	group, groupPort, err := parseMulticastAddress(*multicastAddress)
	if err != nil {
		fmt.Fprintf(os.Stderr, "invalid -multicast: %v\n", err)
		return 1
	}
	if *port < 0 || *port > 65535 {
		fmt.Fprintf(os.Stderr, "invalid -port: %d\n", *port)
		return 1
	}
	protocol := v2.ProtocolHTTP
	if *https {
		protocol = v2.ProtocolHTTPS
	}
	if !v2.DeviceType(*deviceType).Valid() {
		fmt.Fprintf(os.Stderr, "invalid -device-type %q\n", *deviceType)
		return 1
	}

	identity, err := discovery.LoadOrCreateIdentity(*identityDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "load identity: %v\n", err)
		return 1
	}

	service, err := discovery.New(discovery.Config{
		Alias:            *alias,
		DeviceModel:      *deviceModel,
		DeviceType:       v2.DeviceType(*deviceType),
		Protocol:         protocol,
		HTTPPort:         uint16(*port),
		MulticastGroup:   group,
		MulticastPort:    groupPort,
		Identity:         identity,
		RegisterTimeout:  *registerTimeout,
		AnnounceInterval: *announceInterval,
		Logger:           logger,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "configure discovery: %v\n", err)
		return 1
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if !*jsonOutput {
		// -port 0 lets the OS choose, so *port is not the port that will be
		// used. The authoritative value is logged by the service once bound.
		portDescription := "auto"
		if *port != 0 {
			portDescription = strconv.Itoa(*port)
		}
		fmt.Printf("localsend-go discovery: alias=%q fingerprint=%s protocol=%s port=%s group=%s:%d\n",
			*alias, identity.Fingerprint(), protocol, portDescription, group, groupPort)
	}

	printerDone := make(chan struct{})
	go func() {
		defer close(printerDone)
		for event := range service.Events() {
			printEvent(event, *jsonOutput)
		}
	}()

	runErr := service.Run(ctx)
	<-printerDone
	if runErr != nil {
		fmt.Fprintf(os.Stderr, "discovery stopped: %v\n", runErr)
		return 1
	}
	return 0
}

func printEvent(event discovery.Event, asJSON bool) {
	if asJSON {
		kind := "updated"
		if event.New {
			kind = "discovered"
		}
		output := struct {
			Event  string           `json:"event"`
			Device discovery.Device `json:"device"`
		}{Event: kind, Device: event.Device}
		_ = json.NewEncoder(os.Stdout).Encode(output)
		return
	}

	address := "-"
	protocol := "-"
	if primary, ok := event.Device.PrimaryAddress(); ok {
		address = net.JoinHostPort(primary.IP.String(), strconv.Itoa(int(primary.Port)))
		protocol = string(primary.Protocol)
	}
	kind := "updated"
	if event.New {
		kind = "discovered"
	}
	fmt.Printf("%-10s alias=%q address=%s protocol=%s version=%s type=%s model=%q fingerprint=%s confirmed=%t\n",
		kind,
		event.Device.Alias,
		address,
		protocol,
		event.Device.Version,
		event.Device.DeviceType,
		event.Device.DeviceModel,
		event.Device.Fingerprint,
		event.Device.Confirmed,
	)
}

func parseMulticastAddress(value string) (netip.Addr, uint16, error) {
	addressPort, err := netip.ParseAddrPort(value)
	if err != nil {
		return netip.Addr{}, 0, err
	}
	address := addressPort.Addr()
	if !address.Is4() || !address.IsMulticast() {
		return netip.Addr{}, 0, fmt.Errorf("%s is not an IPv4 multicast address", address)
	}
	if addressPort.Port() == 0 {
		return netip.Addr{}, 0, fmt.Errorf("port must not be zero")
	}
	return address, addressPort.Port(), nil
}

func defaultIdentityDirectory() (string, error) {
	configDir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(configDir, "localsend-go"), nil
}
