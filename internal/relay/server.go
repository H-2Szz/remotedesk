package relay

import (
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pion/turn/v5"

	"remotedesk/internal/protocol"
)

type Config struct {
	PublicIP      string
	Listen        string
	Realm         string
	SharedSecret  string
	MinPort       uint16
	MaxPort       uint16
	CredentialTTL time.Duration
	EnableTCP     bool
}

func DefaultConfig() Config {
	return Config{
		Listen:        ":3478",
		Realm:         "remotedesk",
		MinPort:       49160,
		MaxPort:       49200,
		CredentialTTL: 24 * time.Hour,
		EnableTCP:     true,
	}
}

type Server struct {
	config    Config
	turn      *turn.Server
	port      int
	closeOnce sync.Once
	closeErr  error
}

func New(config Config) (*Server, error) {
	defaults := DefaultConfig()
	if config.Listen == "" {
		config.Listen = defaults.Listen
	}
	if config.Realm == "" {
		config.Realm = defaults.Realm
	}
	if config.MinPort == 0 {
		config.MinPort = defaults.MinPort
	}
	if config.MaxPort == 0 {
		config.MaxPort = defaults.MaxPort
	}
	if config.CredentialTTL <= 0 {
		config.CredentialTTL = defaults.CredentialTTL
	}
	if err := validateConfig(config); err != nil {
		return nil, err
	}

	publicIP := net.ParseIP(config.PublicIP)
	udpListener, err := net.ListenPacket("udp4", config.Listen)
	if err != nil {
		return nil, fmt.Errorf("listen for TURN UDP: %w", err)
	}
	port := udpListener.LocalAddr().(*net.UDPAddr).Port
	host, _, err := net.SplitHostPort(config.Listen)
	if err != nil {
		udpListener.Close()
		return nil, err
	}
	if host == "" {
		host = "0.0.0.0"
	}

	packetGenerator := &turn.RelayAddressGeneratorPortRange{
		RelayAddress: publicIP,
		Address:      host,
		MinPort:      config.MinPort,
		MaxPort:      config.MaxPort,
	}
	serverConfig := turn.ServerConfig{
		Realm:             config.Realm,
		AuthHandler:       turn.LongTermTURNRESTAuthHandler(config.SharedSecret, nil),
		PacketConnConfigs: []turn.PacketConnConfig{{PacketConn: udpListener, RelayAddressGenerator: packetGenerator}},
	}
	var tcpListener net.Listener
	if config.EnableTCP {
		tcpListenAddress := net.JoinHostPort(host, strconv.Itoa(port))
		tcpListener, err = net.Listen("tcp4", tcpListenAddress)
		if err != nil {
			udpListener.Close()
			return nil, fmt.Errorf("listen for TURN TCP: %w", err)
		}
		serverConfig.ListenerConfigs = []turn.ListenerConfig{{
			Listener: tcpListener,
			RelayAddressGenerator: &turn.RelayAddressGeneratorPortRange{
				RelayAddress: publicIP,
				Address:      host,
				MinPort:      config.MinPort,
				MaxPort:      config.MaxPort,
			},
		}}
	}
	turnServer, err := turn.NewServer(serverConfig)
	if err != nil {
		udpListener.Close()
		if tcpListener != nil {
			tcpListener.Close()
		}
		return nil, fmt.Errorf("start TURN server: %w", err)
	}
	return &Server{config: config, turn: turnServer, port: port}, nil
}

func (s *Server) ICEServers(deviceID string) []protocol.ICEServer {
	deviceID = strings.NewReplacer(":", "", "-", "").Replace(strings.TrimSpace(deviceID))
	username, credential, err := turn.GenerateLongTermTURNRESTCredentials(s.config.SharedSecret, deviceID, s.config.CredentialTTL)
	if err != nil {
		return nil
	}
	address := net.JoinHostPort(s.config.PublicIP, strconv.Itoa(s.port))
	urls := []string{"turn:" + address + "?transport=udp"}
	if s.config.EnableTCP {
		urls = append(urls, "turn:"+address+"?transport=tcp")
	}
	return []protocol.ICEServer{
		{URLs: []string{"stun:" + address}},
		{URLs: urls, Username: username, Credential: credential},
	}
}

func (s *Server) Port() int { return s.port }

func (s *Server) Close() error {
	s.closeOnce.Do(func() { s.closeErr = s.turn.Close() })
	return s.closeErr
}

func validateConfig(config Config) error {
	if ip := net.ParseIP(config.PublicIP); ip == nil || ip.To4() == nil {
		return errors.New("TURN public IP must be a valid IPv4 address")
	}
	if _, _, err := net.SplitHostPort(config.Listen); err != nil {
		return errors.New("TURN listen address must include a port")
	}
	if len(config.Realm) < 1 || len(config.Realm) > 128 {
		return errors.New("TURN realm must be between 1 and 128 characters")
	}
	if len(config.SharedSecret) < 32 {
		return errors.New("TURN shared secret must contain at least 32 characters")
	}
	if config.MinPort > config.MaxPort || int(config.MaxPort-config.MinPort)+1 < 8 {
		return errors.New("TURN relay range must contain at least 8 ports")
	}
	if config.CredentialTTL < time.Hour || config.CredentialTTL > 7*24*time.Hour {
		return errors.New("TURN credential lifetime must be between 1 hour and 7 days")
	}
	return nil
}
