package tsubasa

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

type member struct {
	ClientID    int
	Incarnation string
	Enable      bool
	ExpiryTime  int64
}

// reconcilePeers keeps credentials stable across client edits. Membership
// incarnation prevents a detached and reattached client from retaining access.
func reconcilePeers(ctx context.Context, db *gorm.DB, inboundID int) ([]model.TsubasaPeer, bool, error) {
	var active []model.TsubasaPeer
	changed := false
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var members []member
		if err := tx.Table("client_inbounds AS ci").
			Select("ci.client_id, ci.incarnation, clients.enable, clients.expiry_time").
			Joins("JOIN clients ON clients.id = ci.client_id").
			Where("ci.inbound_id = ?", inboundID).Order("ci.client_id").
			Limit(MaxPeers + 1).Scan(&members).Error; err != nil {
			return err
		}
		if len(members) > MaxPeers {
			return errors.New("the local Tsubasa inbound can have at most 64 attached clients")
		}

		var saved []model.TsubasaPeer
		if err := tx.Where("inbound_id = ?", inboundID).Find(&saved).Error; err != nil {
			return err
		}
		want := make(map[int]member, len(members))
		for _, member := range members {
			want[member.ClientID] = member
		}
		kept := make(map[int]model.TsubasaPeer, len(saved))
		var used [256]bool
		for _, peer := range saved {
			member, exists := want[peer.ClientID]
			if exists && member.Incarnation == peer.Incarnation && peer.Slot >= 2 &&
				peer.Slot <= 254 && !used[peer.Slot] && peer.Password != "" {
				kept[peer.ClientID] = peer
				used[peer.Slot] = true
				continue
			}
			if err := tx.Delete(&peer).Error; err != nil {
				return err
			}
			changed = true
		}

		next := uint8(2)
		now := time.Now().UnixMilli()
		for _, member := range members {
			peer, exists := kept[member.ClientID]
			if !exists {
				for used[next] {
					next++
				}
				peer = model.TsubasaPeer{
					InboundID: inboundID, ClientID: member.ClientID, Incarnation: member.Incarnation,
					Slot: next, Password: rand.Text(),
				}
				if err := tx.Create(&peer).Error; err != nil {
					return err
				}
				used[next] = true
				changed = true
			}
			if member.Enable && (member.ExpiryTime == 0 || member.ExpiryTime > now) {
				active = append(active, peer)
			}
		}
		return nil
	})
	return active, changed, err
}

// PeerForLink returns the issued credential only for a current enabled attachment.
func PeerForLink(db *gorm.DB, inboundID int, email string) (model.TsubasaPeer, bool) {
	var peer model.TsubasaPeer
	query := db.Model(&peer).
		Joins("JOIN client_inbounds AS ci ON ci.inbound_id = tsubasa_peers.inbound_id AND ci.client_id = tsubasa_peers.client_id AND ci.incarnation = tsubasa_peers.incarnation").
		Joins("JOIN clients ON clients.id = ci.client_id").
		Where("ci.inbound_id = ? AND clients.email = ? AND clients.enable = ? AND (clients.expiry_time = 0 OR clients.expiry_time IS NULL OR clients.expiry_time > ?)",
			inboundID, email, true, time.Now().UnixMilli())
	err := query.First(&peer).Error
	return peer, err == nil
}

func (c Config) peersConfig(peers []model.TsubasaPeer) string {
	var text strings.Builder
	for _, peer := range peers {
		// Names are generated from database IDs, never arbitrary TOML keys.
		fmt.Fprintf(&text, "[client-%d]\npassword = %q\nips = [%q]\n\n",
			peer.ClientID, peer.Password, c.peerIP(peer.Slot).String())
	}
	return text.String()
}
