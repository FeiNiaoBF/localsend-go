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

	"localsend-go/internal/app"
	v2 "localsend-go/internal/protocol/v2"
)

func main() {
	os.Exit(run())
}

func run() int {
	// run parses flags, validates the flag-level conversions, builds the
	// composition root, prints events, and blocks in app.Run until shutdown.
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
		port             = flag.Int("port", v2.DefaultPort, "HTTP(S) server port")
		multicastAddress = flag.String("multicast", v2.DefaultMulticastAddress, "IPv4 multicast group and port used for discovery")
		https            = flag.Bool("https", true, "serve HTTPS and announce the https protocol")
		identityDir      = flag.String("identity", defaultIdentityDir, "directory for cert.pem and key.pem")
		registerTimeout  = flag.Duration("register-timeout", 2*time.Second, "timeout for each outgoing register request")
		announceInterval = flag.Duration("announce-interval", 0, "repeat announcements at this interval; 0 announces once at startup")
		receiveDir       = flag.String("receive-dir", "", "directory for received files; empty disables receiving")
		acceptTransfers  = flag.Bool("accept", false, "accept incoming transfers without prompting; requires -receive-dir")
		jsonOutput       = flag.Bool("json", false, "print one JSON object per device event")
		debug            = flag.Bool("debug", false, "enable debug logging")
	)
	flag.Parse()

	if *acceptTransfers && *receiveDir == "" {
		fmt.Fprintln(os.Stderr, "-accept requires -receive-dir")
		return 1
	}

	level := slog.LevelInfo
	if *debug {
		level = slog.LevelDebug
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))

	// String to netip.Addr and uint16: the third boundary conversion. All three
	// flags share one policy, a bad value exits before any socket is opened.
	group, groupPort, err := parseMulticastAddress(*multicastAddress)
	if err != nil {
		fmt.Fprintf(os.Stderr, "invalid -multicast: %v\n", err)
		return 1
	}
	// 53317 is only the default, not the only valid value: several instances on
	// one host, port conflicts, and matching a configured LocalSend peer all
	// need another port. flag.Int yields an int and the app config takes a
	// uint16, and Go's integer conversions truncate silently, so the range is
	// checked here. Zero means "let the OS choose".
	if *port < 0 || *port > 65535 {
		fmt.Fprintf(os.Stderr, "invalid -port: %d\n", *port)
		return 1
	}
	protocol := v2.ProtocolHTTP
	if *https {
		protocol = v2.ProtocolHTTPS
	}
	// String to enum; the only place this conversion can fail.
	if !v2.DeviceType(*deviceType).Valid() {
		fmt.Fprintf(os.Stderr, "invalid -device-type %q\n", *deviceType)
		return 1
	}

	application, err := app.New(app.Config{
		Alias:            *alias,
		DeviceModel:      *deviceModel,
		DeviceType:       v2.DeviceType(*deviceType),
		Protocol:         protocol,
		Port:             uint16(*port),
		MulticastGroup:   group,
		MulticastPort:    groupPort,
		IdentityDir:      *identityDir,
		ReceiveDir:       *receiveDir,
		AcceptTransfers:  *acceptTransfers,
		RegisterTimeout:  *registerTimeout,
		AnnounceInterval: *announceInterval,
		Logger:           logger,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "configure app: %v\n", err)
		return 1
	}

	// Ctrl+C or SIGTERM cancels ctx. Run returns nil on that path, so an
	// interrupt exits with status 0; only real failures produce status 1.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if !*jsonOutput {
		// The banner is for humans; app.Port is authoritative even when -port
		// was zero. -json mode leaves stdout to events.
		receive := "disabled"
		if *receiveDir != "" {
			receive = *receiveDir
			if *acceptTransfers {
				receive += " (accept)"
			} else {
				receive += " (reject)"
			}
		}
		fmt.Printf("localsend-go discovery: alias=%q fingerprint=%s protocol=%s port=%d group=%s:%d receive=%s\n",
			*alias, application.Info().Fingerprint, protocol, application.Port(), group, groupPort, receive)
	}

	// Run and ranging over Events both block until shutdown, and a goroutine can
	// only block in one place, so the consumer has to live here. Draining only
	// after Run returns would let the 64-slot buffer fill up, at which point
	// emit starts dropping updates.
	printerDone := make(chan struct{})
	go func() {
		// Deferred so a panic in printEvent still signals the waiter. Close
		// rather than send: closing never blocks, wakes any number of waiters,
		// and does not require one to be present.
		defer close(printerDone)
		// range drains buffered events before observing the close, so nothing
		// emitted before shutdown is lost.
		for event := range application.Events() {
			printEvent(event, *jsonOutput)
		}
	}()

	// Run's deferred closeEvents closes the channel on every return path, so
	// this receive cannot block forever.
	runErr := application.Run(ctx)
	// Wait for the final events to be printed; os.Exit would otherwise kill the
	// printer with buffered events still pending.
	<-printerDone
	if runErr != nil {
		fmt.Fprintf(os.Stderr, "discovery stopped: %v\n", runErr)
		return 1
	}
	return 0
}

func printEvent(event app.Event, asJSON bool) {
	if asJSON {
		kind := "updated"
		if event.New {
			kind = "discovered"
		}
		output := struct {
			Event  string     `json:"event"`
			Device app.Device `json:"device"`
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
