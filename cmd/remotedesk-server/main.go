package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"remotedesk/internal/relay"
	"remotedesk/internal/server"
	"remotedesk/internal/session"
	"remotedesk/internal/signaling"
)

const version = "0.3.0-dev"

func main() {
	listen := os.Getenv("REMOTEDESK_LISTEN")
	if listen == "" {
		listen = ":8080"
	}
	tlsCertificate := os.Getenv("REMOTEDESK_TLS_CERT")
	tlsKey := os.Getenv("REMOTEDESK_TLS_KEY")
	if (tlsCertificate == "") != (tlsKey == "") {
		slog.Error("REMOTEDESK_TLS_CERT and REMOTEDESK_TLS_KEY must be configured together")
		os.Exit(2)
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	registry := session.NewRegistry()
	signalingConfig := signaling.DefaultConfig()
	var relayServer *relay.Server
	turnPublicIP := os.Getenv("REMOTEDESK_TURN_PUBLIC_IP")
	if turnPublicIP != "" {
		turnSecret := os.Getenv("REMOTEDESK_TURN_SECRET")
		if turnSecret == "" {
			logger.Error("REMOTEDESK_TURN_SECRET is required when TURN is enabled")
			os.Exit(2)
		}
		turnConfig := relay.DefaultConfig()
		turnConfig.PublicIP = turnPublicIP
		turnConfig.SharedSecret = turnSecret
		if value := os.Getenv("REMOTEDESK_TURN_LISTEN"); value != "" {
			turnConfig.Listen = value
		}
		if value := os.Getenv("REMOTEDESK_TURN_REALM"); value != "" {
			turnConfig.Realm = value
		}
		var err error
		turnConfig.MinPort, err = uint16Environment("REMOTEDESK_TURN_MIN_PORT", turnConfig.MinPort)
		if err != nil {
			logger.Error("invalid TURN minimum port", "error", err)
			os.Exit(2)
		}
		turnConfig.MaxPort, err = uint16Environment("REMOTEDESK_TURN_MAX_PORT", turnConfig.MaxPort)
		if err != nil {
			logger.Error("invalid TURN maximum port", "error", err)
			os.Exit(2)
		}
		relayServer, err = relay.New(turnConfig)
		if err != nil {
			logger.Error("TURN server startup failed", "error", err)
			os.Exit(1)
		}
		defer relayServer.Close()
		signalingConfig.ICEProvider = relayServer.ICEServers
		logger.Info("TURN relay enabled", "publicIP", turnPublicIP, "port", relayServer.Port(), "relayMinPort", turnConfig.MinPort, "relayMaxPort", turnConfig.MaxPort, "tcp", turnConfig.EnableTCP)
	} else {
		logger.Warn("TURN relay is disabled; peers behind restrictive NAT may not connect")
	}
	signalingServer := signaling.New(registry, logger, signalingConfig)
	httpServer := &http.Server{
		Addr:              listen,
		Handler:           server.NewHandler(registry, version, signalingServer),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := httpServer.Shutdown(shutdownCtx); err != nil {
			logger.Error("graceful shutdown failed", "error", err)
		}
	}()

	logger.Info("RemoteDesk server starting", "listen", listen, "version", version, "nativeTLS", tlsCertificate != "")
	var err error
	if tlsCertificate != "" {
		err = httpServer.ListenAndServeTLS(tlsCertificate, tlsKey)
	} else {
		err = httpServer.ListenAndServe()
	}
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		logger.Error("server stopped unexpectedly", "error", err)
		os.Exit(1)
	}
	logger.Info("RemoteDesk server stopped")
}

func uint16Environment(name string, fallback uint16) (uint16, error) {
	value := os.Getenv(name)
	if value == "" {
		return fallback, nil
	}
	parsed, err := strconv.ParseUint(value, 10, 16)
	if err != nil || parsed == 0 {
		return 0, errors.New(name + " must be an integer between 1 and 65535")
	}
	return uint16(parsed), nil
}
