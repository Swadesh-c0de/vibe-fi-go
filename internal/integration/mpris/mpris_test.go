package mpris

import (
	"os"

	"github.com/godbus/dbus/v5"
	"testing"
	"vibe-fi/internal/player"
)

func TestPlayerInterfaceMetadata(t *testing.T) {
	mock := player.NewMockPlayer()
	_ = mock.Load("test.mp3", "replace")
	_ = mock.SetProperty("force-media-title", "The Beatles - Hey Jude")

	srv := &Server{
		player: mock,
	}
	pIface := &PlayerInterface{srv: srv}

	meta, err := pIface.Metadata()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	titleVar, ok := meta["xesam:title"]
	if !ok {
		t.Errorf("missing xesam:title in metadata")
	}
	if titleVar.Value() != "Hey Jude" {
		t.Errorf("expected title 'Hey Jude', got '%v'", titleVar.Value())
	}

	artistVar, ok := meta["xesam:artist"]
	if !ok {
		t.Errorf("missing xesam:artist in metadata")
	}
	artists, ok := artistVar.Value().([]string)
	if !ok || len(artists) == 0 || artists[0] != "The Beatles" {
		t.Errorf("expected artist 'The Beatles', got '%v'", artistVar.Value())
	}
}

func TestServerEmitNilSafety(t *testing.T) {
	// Ensure nil receiver or nil props does not panic
	var srv *Server
	srv.EmitPlaybackStatus("Playing")
	srv.EmitTrack("Title", "Artist", 120.0)
	srv.EmitVolume(80)
	srv.EmitSeeked(5000000)
	srv.Stop()

	srv2 := &Server{}
	srv2.EmitPlaybackStatus("Playing")
	srv2.EmitTrack("Title", "Artist", 120.0)
	srv2.EmitVolume(80)
	srv2.EmitSeeked(5000000)
	srv2.Stop()
}

func TestDBusPlaybackProperties(t *testing.T) {
	if os.Getenv("VIBE_TEST_DBUS") != "1" {
		t.Skip("requires a private D-Bus session")
	}
	mock := player.NewMockPlayer()
	if err := mock.LoadAt("/fixture.flac", "replace", 12); err != nil {
		t.Fatal(err)
	}
	server := StartServer(mock, nil)
	if server == nil {
		t.Fatal("could not start MPRIS server")
	}
	defer server.Stop()
	client, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	object := client.Object("org.mpris.MediaPlayer2.vibe_fi", "/org/mpris/MediaPlayer2")
	read := func(property string) any {
		t.Helper()
		var value dbus.Variant
		if err := object.Call("org.freedesktop.DBus.Properties.Get", 0, playerInterfaceName, property).Store(&value); err != nil {
			t.Fatal(err)
		}
		return value.Value()
	}
	if got := read("Position"); got != int64(12000000) {
		t.Fatalf("position = %v, want 12000000 microseconds", got)
	}
	if err := mock.Seek(4); err != nil {
		t.Fatal(err)
	}
	server.EmitPlaybackStatus("Playing")
	server.EmitTrack("Track title", "Artist name", 23)
	server.EmitVolume(30)
	var values map[string]dbus.Variant
	if err := object.Call("org.freedesktop.DBus.Properties.GetAll", 0, playerInterfaceName).Store(&values); err != nil {
		t.Fatal(err)
	}
	if position := values["Position"].Value(); position != int64(16000000) {
		t.Fatalf("position after seek = %v", position)
	}
	if status := values["PlaybackStatus"].Value(); status != "Playing" {
		t.Fatalf("playback status = %v", status)
	}
	if metadata, ok := values["Metadata"].Value().(map[string]dbus.Variant); !ok || metadata["xesam:title"].Value() != "Track title" {
		t.Fatalf("metadata = %v", values["Metadata"])
	}
	if volume := values["Volume"].Value(); volume != 0.3 {
		t.Fatalf("volume = %v", volume)
	}
	if err := object.Call("org.freedesktop.DBus.Properties.Set", 0, playerInterfaceName, "PlaybackStatus", dbus.MakeVariant("Stopped")).Err; err == nil {
		t.Fatal("D-Bus client wrote a read-only property")
	}
}
