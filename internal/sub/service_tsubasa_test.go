package sub

import (
	"net/url"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

func TestTsubasaOnlySubscription(t *testing.T) {
	initSubDB(t)
	db := database.GetDB()
	inbound := &model.Inbound{
		Tag: "tsubasa-sub", Protocol: model.Tsubasa, Port: 15300, Enable: true,
		Settings: `{"tunAddress":"10.180.0.1/24"}`,
	}
	client := &model.ClientRecord{Enable: true, Email: "tsubasa-user", SubID: "tsubasa-only"}
	for _, value := range []any{inbound, client} {
		if err := db.Create(value).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Create(&model.ClientInbound{InboundId: inbound.Id, ClientId: client.Id}).Error; err != nil {
		t.Fatal(err)
	}
	var link model.ClientInbound
	if err := db.Where("inbound_id = ? AND client_id = ?", inbound.Id, client.Id).Take(&link).Error; err != nil {
		t.Fatal(err)
	}
	peer := &model.TsubasaPeer{
		InboundID: inbound.Id, ClientID: client.Id, Incarnation: link.Incarnation,
		Slot: 2, Password: "fake-test-password",
	}
	if err := db.Create(peer).Error; err != nil {
		t.Fatal(err)
	}
	svc := &SubService{}
	t.Cleanup(svc.enableSettingsCache())
	for _, name := range []string{"raw", "manual-import page"} {
		t.Run(name, func(t *testing.T) {
			req := svc.ForRequest("sub.example.test")
			req.subscriptionBody = name == "raw"
			if !req.subscriptionBody {
				req.linkFilter = handImportLinkFilter()
			}
			links, _, _, _, err := req.getSubs(client.SubID)
			if err != nil || len(links) != 1 {
				t.Fatalf("subscription returned %d links, error = %v", len(links), err)
			}
			parsed, err := url.Parse(links[0])
			if err != nil || parsed.Scheme != "tsubasa" || parsed.Host != "sub.example.test:15300" ||
				parsed.User.Username() != peer.Password || parsed.Query().Get("ip") != "10.180.0.2/24" {
				t.Fatal("subscription link did not include the correct Tsubasa peer")
			}
		})
	}
}
