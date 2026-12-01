package core

import (
	"context"
	"encoding/json"
	"testing"
)

func TestDevicePlatformDeclarationAndSnapshots(t *testing.T) {
	identity, err := makeTLSConfig()
	if err != nil {
		t.Fatal(err)
	}
	request := engineRequest()
	request.Config.DeviceName = "phone-server"
	for _, platform := range []DevicePlatform{DevicePlatformCLI, DevicePlatformDesktop, DevicePlatformMinecraft, DevicePlatformPhone, DevicePlatformWear} {
		t.Run(string(platform), func(t *testing.T) {
			e := NewEngine(Options{DevicePlatform: platform})
			defer e.Close()
			if e.Snapshot().Platform != platform {
				t.Fatal("stopped engine lost its host platform")
			}
			c := newICECoordinator(context.Background(), request, DefaultPlatform{}, e.devicePlatform, nil, identity, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", 1, func(Event) {}, func(NetworkSnapshot) {})
			defer c.cancel()
			data, err := json.Marshal(c.memberDeclaration(c.ctx, c.platform, request))
			if err != nil {
				t.Fatal(err)
			}
			var declaration struct {
				Platform   string `json:"platform"`
				DeviceName string `json:"device_name"`
			}
			if err := json.Unmarshal(data, &declaration); err != nil || declaration.Platform != string(platform) || declaration.DeviceName != request.Config.DeviceName {
				t.Fatalf("wire declaration: %+v, %v", declaration, err)
			}
			member := c.room.directory[request.Config.DeviceName]
			data, err = json.Marshal(iceSignalMessage{RoomState: []voiceRoomMember{member}, StateRevision: 1})
			if err != nil {
				t.Fatal(err)
			}
			var directory iceSignalMessage
			if err := json.Unmarshal(data, &directory); err != nil || !c.room.installDirectory(directory, nil) {
				t.Fatalf("room directory rejected the platform: %v", err)
			}
			if members := c.room.snapshot().Members; len(members) != 1 || members[0].Platform != platform {
				t.Fatalf("room snapshot lost the platform: %+v", members)
			}
		})
	}
}
