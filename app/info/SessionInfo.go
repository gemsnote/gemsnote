package info

import (
	"time"

	"gopkg.in/mgo.v2/bson"
)

type Session struct {
	Id          bson.ObjectId `bson:"_id,omitempty"`
	SessionId   string
	LoginTimes  int
	Captcha     string
	UserId      string
	Kind        string
	CreatedTime time.Time
	UpdatedTime time.Time
}
