package relay

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"
)

func TestServerIssuesEphemeralICECredentials(t *testing.T) {
	server, err := New(Config{
		PublicIP: "127.0.0.1", Listen: "127.0.0.1:0", Realm: "remotedesk-test",
		SharedSecret: strings.Repeat("s", 32), MinPort: 55000, MaxPort: 55015,
		CredentialTTL: time.Hour, EnableTCP: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	servers := server.ICEServers("ABCD-EFGH-IJKL-MNOP")
	if len(servers) != 2 || len(servers[1].URLs) != 2 {
		t.Fatalf("ICEServers() = %+v", servers)
	}
	if servers[1].Username == "" || servers[1].Credential == "" {
		t.Fatal("TURN credentials were not generated")
	}
	if !strings.Contains(servers[1].Username, ":ABCDEFGHIJKLMNOP") {
		t.Fatalf("TURN username does not bind the device id: %q", servers[1].Username)
	}
}

func TestConfigRejectsShortSecret(t *testing.T) {
	_, err := New(Config{PublicIP: "127.0.0.1", Listen: "127.0.0.1:0", SharedSecret: "short", MinPort: 55000, MaxPort: 55015, CredentialTTL: time.Hour})
	if err == nil {
		t.Fatal("short TURN secret was accepted")
	}
}

func TestWebRTCConnectsThroughTURNRelay(t *testing.T) {
	server, err := New(Config{
		PublicIP: "127.0.0.1", Listen: "127.0.0.1:0", Realm: "remotedesk-test",
		SharedSecret: strings.Repeat("r", 32), MinPort: 55016, MaxPort: 55039,
		CredentialTTL: time.Hour, EnableTCP: false,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	issued := server.ICEServers("ABCDEFGHIJKLMNOP")
	turnConfig := issued[1]
	configuration := webrtc.Configuration{
		ICETransportPolicy: webrtc.ICETransportPolicyRelay,
		ICEServers:         []webrtc.ICEServer{{URLs: turnConfig.URLs, Username: turnConfig.Username, Credential: turnConfig.Credential}},
	}
	controller, err := webrtc.NewPeerConnection(configuration)
	if err != nil {
		t.Fatal(err)
	}
	defer controller.Close()
	target, err := webrtc.NewPeerConnection(configuration)
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()

	received := make(chan string, 1)
	target.OnDataChannel(func(channel *webrtc.DataChannel) {
		channel.OnMessage(func(message webrtc.DataChannelMessage) { received <- string(message.Data) })
	})
	channel, err := controller.CreateDataChannel("turn-test", nil)
	if err != nil {
		t.Fatal(err)
	}
	opened := make(chan struct{})
	channel.OnOpen(func() { close(opened) })

	offer, err := controller.CreateOffer(nil)
	if err != nil {
		t.Fatal(err)
	}
	controllerGathered := webrtc.GatheringCompletePromise(controller)
	if err := controller.SetLocalDescription(offer); err != nil {
		t.Fatal(err)
	}
	select {
	case <-controllerGathered:
	case <-time.After(5 * time.Second):
		t.Fatal("controller ICE gathering timed out")
	}
	if err := target.SetRemoteDescription(*controller.LocalDescription()); err != nil {
		t.Fatal(err)
	}
	answer, err := target.CreateAnswer(nil)
	if err != nil {
		t.Fatal(err)
	}
	targetGathered := webrtc.GatheringCompletePromise(target)
	if err := target.SetLocalDescription(answer); err != nil {
		t.Fatal(err)
	}
	select {
	case <-targetGathered:
	case <-time.After(5 * time.Second):
		t.Fatal("target ICE gathering timed out")
	}
	if err := controller.SetRemoteDescription(*target.LocalDescription()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-opened:
	case <-time.After(8 * time.Second):
		t.Fatal("TURN-relayed data channel did not open")
	}
	if err := channel.SendText("through-turn"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	select {
	case value := <-received:
		if value != "through-turn" {
			t.Fatalf("received %q", value)
		}
	case <-ctx.Done():
		t.Fatal("TURN-relayed data message was not received")
	}
}
