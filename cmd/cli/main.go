package main

import (
	"context"
	"encoding/json"
	"errors"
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
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "send":
			return runSend(os.Args[2:])
		case "discover":
			os.Args = append([]string{os.Args[0]}, os.Args[2:]...)
		}
	}
	return runDiscover()
}

func runDiscover() int {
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
		announceInterval = flag.Duration("announce-interval", 30*time.Second, "repeat announcements at this interval; 0 announces once at startup and disables device expiry")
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

func runSend(args []string) int {
	defaultAlias, err := os.Hostname()
	if err != nil || defaultAlias == "" {
		defaultAlias = "localsend-go"
	}
	defaultIdentityDir, err := defaultIdentityDirectory()
	if err != nil {
		fmt.Fprintf(os.Stderr, "cannot determine identity directory: %v\n", err)
		return 1
	}

	flags := flag.NewFlagSet("send", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	var (
		alias            = flags.String("alias", defaultAlias, "display name announced to other devices")
		deviceModel      = flags.String("device-model", "", "optional device model shown to other devices")
		deviceType       = flags.String("device-type", "headless", "mobile | desktop | web | headless | server")
		port             = flags.Int("port", 0, "HTTP(S) server port; 0 lets the OS choose")
		multicastAddress = flags.String("multicast", v2.DefaultMulticastAddress, "IPv4 multicast group and port used for discovery")
		https            = flags.Bool("https", true, "serve HTTPS and announce the https protocol")
		identityDir      = flags.String("identity", defaultIdentityDir, "directory for cert.pem and key.pem")
		to               = flags.String("to", "", "target alias, fingerprint, or http(s)://host:port")
		fingerprint      = flags.String("fingerprint", "", "pinned SHA-256 fingerprint for an HTTPS target")
		discoverTimeout  = flags.Duration("discover-timeout", 10*time.Second, "time to wait for an alias or fingerprint target")
		debug            = flags.Bool("debug", false, "enable debug logging")
	)
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	files := flags.Args()
	if *to == "" {
		fmt.Fprintln(os.Stderr, "-to is required")
		return 2
	}
	if len(files) == 0 {
		fmt.Fprintln(os.Stderr, "at least one file is required")
		return 2
	}

	level := slog.LevelInfo
	if *debug {
		level = slog.LevelDebug
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))

	group, groupPort, err := parseMulticastAddress(*multicastAddress)
	if err != nil {
		fmt.Fprintf(os.Stderr, "invalid -multicast: %v\n", err)
		return 2
	}
	if *port < 0 || *port > 65535 {
		fmt.Fprintf(os.Stderr, "invalid -port: %d\n", *port)
		return 2
	}
	if !v2.DeviceType(*deviceType).Valid() {
		fmt.Fprintf(os.Stderr, "invalid -device-type %q\n", *deviceType)
		return 2
	}
	protocol := v2.ProtocolHTTP
	if *https {
		protocol = v2.ProtocolHTTPS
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
		RegisterTimeout:  2 * time.Second,
		AnnounceInterval: 0,
		Logger:           logger,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "configure app: %v\n", err)
		return 1
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	runErr := make(chan error, 1)
	runDone := false
	go func() { runErr <- application.Run(ctx) }()
	defer func() {
		stop()
		if runDone {
			return
		}
		select {
		case <-runErr:
		case <-time.After(10 * time.Second):
		}
	}()

	target, err := application.ResolveTarget(ctx, *to, *fingerprint, *discoverTimeout)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return 0
		}
		select {
		case appErr := <-runErr:
			runDone = true
			if appErr != nil {
				err = fmt.Errorf("app: %w", appErr)
			}
		default:
		}
		fmt.Fprintf(os.Stderr, "resolve target: %v\n", err)
		return 1
	}
	printSendTarget(target)

	lastProgress := make(map[string]int64)
	result, sendErr := application.Send(ctx, target, files, func(event app.SendEvent) {
		printSendEvent(event, lastProgress)
	})
	printSendSummary(result)
	if sendErr != nil {
		if errors.Is(sendErr, context.Canceled) {
			return 0
		}
		fmt.Fprintf(os.Stderr, "send failed: %v\n", sendErr)
		return 1
	}
	return 0
}

func printSendTarget(target app.Target) {
	if len(target.Addresses) == 0 {
		return
	}
	address := target.Addresses[0]
	if target.Fingerprint == "" {
		fmt.Printf("send target: %s (unauthenticated HTTP)\n", address)
		return
	}
	fmt.Printf("send target: %s fingerprint=%s\n", address, target.Fingerprint)
}

func printSendEvent(event app.SendEvent, lastProgress map[string]int64) {
	switch event.State {
	case app.SendPreparing:
		fmt.Printf("preparing target=%s\n", event.Address)
	case app.SendUploading:
		if event.Total > 0 && event.Bytes != event.Total && event.Bytes-lastProgress[event.FileID] < 1<<20 {
			return
		}
		lastProgress[event.FileID] = event.Bytes
		fmt.Printf("uploading %s %d/%d bytes\n", event.FileName, event.Bytes, event.Total)
	case app.SendFileDone:
		fmt.Printf("sent %s (%d bytes)\n", event.FileName, event.Bytes)
	case app.SendCompleted:
		fmt.Println("send completed")
	case app.SendCancelled:
		fmt.Printf("send cancelled: %v\n", event.Err)
	case app.SendFailed:
		fmt.Printf("send failed: %v\n", event.Err)
	}
}

func printSendSummary(result app.SendResult) {
	if len(result.Files) == 0 {
		return
	}
	uploaded := 0
	failed := 0
	for _, file := range result.Files {
		if file.Uploaded {
			uploaded++
		}
		if file.Err != nil {
			failed++
		}
	}
	fmt.Printf("send summary: session=%s address=%s files=%d uploaded=%d failed=%d\n",
		result.SessionID, result.Address, len(result.Files), uploaded, failed)
}

func printEvent(event app.Event, asJSON bool) {
	if asJSON {
		kind := "updated"
		switch {
		case event.Removed:
			kind = "removed"
		case event.New:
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
	switch {
	case event.Removed:
		kind = "removed"
	case event.New:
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
