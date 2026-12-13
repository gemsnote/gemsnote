package service

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/netip"

	"github.com/garyburd/redigo/redis"
	"github.com/revel/revel"
)

var ErrMailDailyLimit = errors.New("mailDailyLimitExceeded")

const mailQuotaTotalKey = "gemsnote:mail:daily:total"

// Use Redis time and a single operation so both limits apply across server
// processes and a denied request cannot consume the other counter.
var reserveMailQuota = redis.NewScript(2, `
local count = tonumber(ARGV[1])
local ipLimit = tonumber(ARGV[2])
local totalLimit = tonumber(ARGV[3])
local trackIP = KEYS[1] ~= KEYS[2]
local ipCount = 0
if trackIP then ipCount = tonumber(redis.call('GET', KEYS[2]) or '0') end
local total = tonumber(redis.call('GET', KEYS[1]) or '0')
if total + count > totalLimit or (trackIP and ipCount + count > ipLimit) then return 0 end
local now = tonumber(redis.call('TIME')[1])
local expires = (math.floor(now / 86400) + 1) * 86400
redis.call('INCRBY', KEYS[1], count)
redis.call('EXPIREAT', KEYS[1], expires)
if trackIP then
    redis.call('INCRBY', KEYS[2], count)
    redis.call('EXPIREAT', KEYS[2], expires)
end
return 1
`)

func dailyMailLimits() (perIP, total int) {
	perIP, total = 3, 20
	if revel.Config != nil {
		perIP = max(0, revel.Config.IntDefault("mail.limit.daily_per_ip", perIP))
		total = max(0, revel.Config.IntDefault("mail.limit.daily_global", total))
	}
	return perIP, total
}

func mailQuotaIPKey(clientIP string) string {
	if clientIP == "" {
		return mailQuotaTotalKey
	}
	address, err := netip.ParseAddr(clientIP)
	if err != nil {
		return "gemsnote:mail:daily:ip:unknown"
	}
	digest := sha256.Sum256([]byte(address.Unmap().WithZone("").String()))
	return "gemsnote:mail:daily:ip:" + hex.EncodeToString(digest[:])
}

func reserveMail(clientIP string, count int) error {
	c, err := mailConnect()
	if err != nil {
		return err
	}
	defer c.Close()
	return reserveMailWithConn(c, clientIP, count)
}

func reserveMailWithConn(c redis.Conn, clientIP string, count int) error {
	perIP, total := dailyMailLimits()
	ok, err := redis.Bool(reserveMailQuota.Do(c, mailQuotaTotalKey, mailQuotaIPKey(clientIP), count, perIP, total))
	if err != nil {
		return errors.New("mailQueueUnavailable")
	}
	if !ok {
		return ErrMailDailyLimit
	}
	return nil
}
