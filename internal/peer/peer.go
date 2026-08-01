package peer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/pion/rtcp"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"

	"remotedesk/internal/protocol"
	"remotedesk/internal/session"
)

const (
	controlChannelLabel    = "control-v1"
	controlChannelProtocol = "remotedesk.control.v1"
	maxControlMessageBytes = 16 << 10
	maxBufferedControlData = 1 << 20
)

type SignalHandler func(kind string, data json.RawMessage)

type Config struct {
	SessionID      string
	Role           session.Role
	ICEServers     []webrtc.ICEServer
	OnSignal       SignalHandler
	EventQueueSize int
}

type EventKind string

const (
	EventConnectionState EventKind = "connection_state"
	EventDataChannelOpen EventKind = "data_channel_open"
	EventControlMessage  EventKind = "control_message"
	EventVideoTrack      EventKind = "video_track"
	EventError           EventKind = "error"
)

type Event struct {
	Kind            EventKind
	ConnectionState webrtc.PeerConnectionState
	Data            []byte
	VideoTrack      *webrtc.TrackRemote
	Err             error
}

type Peer struct {
	config     Config
	connection *webrtc.PeerConnection
	videoTrack *webrtc.TrackLocalStaticSample

	ctx       context.Context
	cancel    context.CancelFunc
	closeOnce sync.Once
	done      chan struct{}
	events    chan Event

	signalMu          sync.Mutex
	pendingCandidates []webrtc.ICECandidateInit

	channelMu      sync.RWMutex
	controlChannel *webrtc.DataChannel
}

func New(config Config) (*Peer, error) {
	if config.SessionID == "" {
		return nil, errors.New("session id is required")
	}
	if config.Role != session.RoleControlling && config.Role != session.RoleControlled {
		return nil, errors.New("peer role must be controlling or controlled")
	}
	if config.OnSignal == nil {
		return nil, errors.New("signal callback is required")
	}
	if config.EventQueueSize <= 0 {
		config.EventQueueSize = 64
	}

	connection, err := webrtc.NewPeerConnection(webrtc.Configuration{
		ICEServers:    config.ICEServers,
		BundlePolicy:  webrtc.BundlePolicyMaxBundle,
		RTCPMuxPolicy: webrtc.RTCPMuxPolicyRequire,
	})
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	peer := &Peer{
		config:     config,
		connection: connection,
		ctx:        ctx,
		cancel:     cancel,
		done:       make(chan struct{}),
		events:     make(chan Event, config.EventQueueSize),
	}
	peer.installConnectionHandlers()
	if err := peer.configureRole(); err != nil {
		connection.Close()
		cancel()
		return nil, err
	}
	return peer, nil
}

func (p *Peer) Events() <-chan Event {
	return p.events
}

func (p *Peer) Done() <-chan struct{} {
	return p.done
}

func (p *Peer) StartOffer() error {
	if p.config.Role != session.RoleControlling {
		return errors.New("only the controlling peer creates the offer")
	}
	p.signalMu.Lock()
	defer p.signalMu.Unlock()

	offer, err := p.connection.CreateOffer(nil)
	if err != nil {
		return err
	}
	if err := p.connection.SetLocalDescription(offer); err != nil {
		return err
	}
	local := p.connection.LocalDescription()
	if local == nil {
		return errors.New("local offer is unavailable")
	}
	return p.emitSignal(protocol.SignalOffer, local)
}

func (p *Peer) HandleSignal(kind string, data json.RawMessage) error {
	p.signalMu.Lock()
	defer p.signalMu.Unlock()

	switch kind {
	case protocol.SignalOffer:
		if p.config.Role != session.RoleControlled {
			return errors.New("controlling peer cannot accept an offer")
		}
		var offer webrtc.SessionDescription
		if err := json.Unmarshal(data, &offer); err != nil {
			return err
		}
		if offer.Type != webrtc.SDPTypeOffer {
			return errors.New("signal does not contain an SDP offer")
		}
		if err := p.connection.SetRemoteDescription(offer); err != nil {
			return err
		}
		if err := p.flushCandidatesLocked(); err != nil {
			return err
		}
		answer, err := p.connection.CreateAnswer(nil)
		if err != nil {
			return err
		}
		if err := p.connection.SetLocalDescription(answer); err != nil {
			return err
		}
		local := p.connection.LocalDescription()
		if local == nil {
			return errors.New("local answer is unavailable")
		}
		return p.emitSignal(protocol.SignalAnswer, local)
	case protocol.SignalAnswer:
		if p.config.Role != session.RoleControlling {
			return errors.New("controlled peer cannot accept an answer")
		}
		var answer webrtc.SessionDescription
		if err := json.Unmarshal(data, &answer); err != nil {
			return err
		}
		if answer.Type != webrtc.SDPTypeAnswer {
			return errors.New("signal does not contain an SDP answer")
		}
		if err := p.connection.SetRemoteDescription(answer); err != nil {
			return err
		}
		return p.flushCandidatesLocked()
	case protocol.SignalICE:
		var candidate webrtc.ICECandidateInit
		if err := json.Unmarshal(data, &candidate); err != nil {
			return err
		}
		if candidate.Candidate == "" {
			return errors.New("ICE candidate is empty")
		}
		if p.connection.RemoteDescription() == nil {
			p.pendingCandidates = append(p.pendingCandidates, candidate)
			return nil
		}
		return p.connection.AddICECandidate(candidate)
	default:
		return errors.New("unsupported WebRTC signal kind")
	}
}

func (p *Peer) SendControl(ctx context.Context, data []byte) error {
	if len(data) == 0 || len(data) > maxControlMessageBytes {
		return errors.New("control message must be between 1 byte and 16 KiB")
	}
	p.channelMu.RLock()
	channel := p.controlChannel
	p.channelMu.RUnlock()
	if channel == nil || channel.ReadyState() != webrtc.DataChannelStateOpen {
		return errors.New("control data channel is not open")
	}
	if channel.BufferedAmount() > maxBufferedControlData {
		return errors.New("control data channel is congested")
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-p.ctx.Done():
		return errors.New("peer connection is closed")
	default:
		return channel.Send(append([]byte(nil), data...))
	}
}

func (p *Peer) WriteH264Sample(data []byte, duration time.Duration) error {
	if p.config.Role != session.RoleControlled || p.videoTrack == nil {
		return errors.New("only the controlled peer can send video")
	}
	if len(data) == 0 || duration <= 0 {
		return errors.New("video sample data and duration are required")
	}
	return p.videoTrack.WriteSample(media.Sample{
		Data:     data,
		Duration: duration,
	})
}

func (p *Peer) RequestKeyFrame(mediaSSRC uint32) error {
	if p.config.Role != session.RoleControlling || mediaSSRC == 0 {
		return errors.New("only the controlling peer can request a video key frame")
	}
	return p.connection.WriteRTCP([]rtcp.Packet{&rtcp.PictureLossIndication{MediaSSRC: mediaSSRC}})
}

func (p *Peer) ConnectionPath() (string, error) {
	sctpTransport := p.connection.SCTP()
	if sctpTransport == nil || sctpTransport.Transport() == nil || sctpTransport.Transport().ICETransport() == nil {
		return "", errors.New("ICE transport is unavailable")
	}
	pair, err := sctpTransport.Transport().ICETransport().GetSelectedCandidatePair()
	if err != nil {
		return "", err
	}
	if pair == nil || pair.Local == nil || pair.Remote == nil {
		return "", errors.New("selected ICE candidate pair is unavailable")
	}
	route := "direct"
	if pair.Local.Typ == webrtc.ICECandidateTypeRelay || pair.Remote.Typ == webrtc.ICECandidateTypeRelay {
		route = "TURN relay"
	}
	return fmt.Sprintf("%s (%s, local=%s, remote=%s)", route, pair.Local.Protocol, pair.Local.Typ, pair.Remote.Typ), nil
}

func (p *Peer) Close() error {
	var closeErr error
	p.closeOnce.Do(func() {
		p.cancel()
		closeErr = p.connection.Close()
		close(p.done)
	})
	return closeErr
}

func (p *Peer) configureRole() error {
	if p.config.Role == session.RoleControlling {
		if _, err := p.connection.AddTransceiverFromKind(
			webrtc.RTPCodecTypeVideo,
			webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionRecvonly},
		); err != nil {
			return err
		}
		protocolName := controlChannelProtocol
		channel, err := p.connection.CreateDataChannel(controlChannelLabel, &webrtc.DataChannelInit{
			Protocol: &protocolName,
		})
		if err != nil {
			return err
		}
		p.configureDataChannel(channel)
		return nil
	}

	videoTrack, err := webrtc.NewTrackLocalStaticSample(
		webrtc.RTPCodecCapability{
			MimeType:  webrtc.MimeTypeH264,
			ClockRate: 90000,
			// Baseline level 4.0 covers 1920x1080 at 30 FPS while remaining
			// compatible with the lower resolution quality presets.
			SDPFmtpLine: "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=42e028",
		},
		"screen",
		"remotedesk",
	)
	if err != nil {
		return err
	}
	rtpSender, err := p.connection.AddTrack(videoTrack)
	if err != nil {
		return err
	}
	p.videoTrack = videoTrack
	go func() {
		buffer := make([]byte, 1500)
		for {
			if _, _, err := rtpSender.Read(buffer); err != nil {
				return
			}
		}
	}()
	return nil
}

func (p *Peer) installConnectionHandlers() {
	p.connection.OnICECandidate(func(candidate *webrtc.ICECandidate) {
		if candidate == nil {
			return
		}
		if err := p.emitSignal(protocol.SignalICE, candidate.ToJSON()); err != nil {
			p.emit(Event{Kind: EventError, Err: err})
		}
	})
	p.connection.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		p.emit(Event{Kind: EventConnectionState, ConnectionState: state})
		if state == webrtc.PeerConnectionStateFailed || state == webrtc.PeerConnectionStateClosed {
			_ = p.Close()
		}
	})
	p.connection.OnDataChannel(func(channel *webrtc.DataChannel) {
		if p.config.Role != session.RoleControlled || channel.Label() != controlChannelLabel || channel.Protocol() != controlChannelProtocol {
			_ = channel.Close()
			return
		}
		p.configureDataChannel(channel)
	})
	p.connection.OnTrack(func(track *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		if p.config.Role != session.RoleControlling || track.Kind() != webrtc.RTPCodecTypeVideo {
			return
		}
		p.emit(Event{Kind: EventVideoTrack, VideoTrack: track})
	})
}

func (p *Peer) configureDataChannel(channel *webrtc.DataChannel) {
	channel.OnOpen(func() {
		p.channelMu.Lock()
		p.controlChannel = channel
		p.channelMu.Unlock()
		p.emit(Event{Kind: EventDataChannelOpen})
	})
	channel.OnMessage(func(message webrtc.DataChannelMessage) {
		if len(message.Data) == 0 || len(message.Data) > maxControlMessageBytes {
			p.emit(Event{Kind: EventError, Err: errors.New("invalid control message size")})
			return
		}
		p.emit(Event{Kind: EventControlMessage, Data: append([]byte(nil), message.Data...)})
	})
	channel.OnError(func(err error) {
		p.emit(Event{Kind: EventError, Err: err})
	})
	channel.OnClose(func() {
		p.channelMu.Lock()
		if p.controlChannel == channel {
			p.controlChannel = nil
		}
		p.channelMu.Unlock()
	})
}

func (p *Peer) flushCandidatesLocked() error {
	for _, candidate := range p.pendingCandidates {
		if err := p.connection.AddICECandidate(candidate); err != nil {
			return err
		}
	}
	p.pendingCandidates = nil
	return nil
}

func (p *Peer) emitSignal(kind string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	p.config.OnSignal(kind, data)
	return nil
}

func (p *Peer) emit(event Event) {
	select {
	case <-p.ctx.Done():
		return
	case p.events <- event:
	default:
		go func() {
			_ = p.Close()
		}()
	}
}

func (p *Peer) String() string {
	return fmt.Sprintf("Peer{session=%s, role=%s}", p.config.SessionID, p.config.Role)
}
