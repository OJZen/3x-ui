package model

// TsubasaPeer stores the credential and tunnel address slot of a local attachment.
// It belongs to the attachment, so reattaching a client issues a fresh credential.
type TsubasaPeer struct {
	InboundID   int    `gorm:"primaryKey;autoIncrement:false"`
	ClientID    int    `gorm:"primaryKey;autoIncrement:false"`
	Incarnation string `gorm:"not null"`
	Slot        uint8  `gorm:"not null"`
	Password    string `json:"-" gorm:"not null"`
}

// TsubasaStatus describes the current core instance and its live counters.
type TsubasaStatus struct {
	State    string `json:"state" example:"running"`
	Sessions int    `json:"sessions" example:"2"`
	Up       int64  `json:"up" example:"1024"`
	Down     int64  `json:"down" example:"2048"`
}
