package service

import (
	"github.com/gemsnote/gemsnote/app/db"
	"github.com/gemsnote/gemsnote/app/info"
	. "github.com/gemsnote/gemsnote/app/lea"
	"github.com/revel/revel"
	"gopkg.in/mgo.v2/bson"
	"strings"
)

// 找回密码
// 修改密码

type PwdService struct {
}

// 1. 找回密码, 通过email找用户,
// 用户存在, 生成code
func (this *PwdService) FindPwd(email, clientIP string) (ok bool, msg string) {
	ok = false
	email = strings.ToLower(strings.TrimSpace(email))
	// Bound recovery emails per address so the public endpoint cannot be used
	// to flood a mailbox. The caller keeps returning a generic success so this
	// never reveals whether an account exists.
	if !PasswordResetRequests.Allow(email) {
		revel.AppLog.Warn("password reset request throttled")
		return true, ""
	}
	userId := userService.GetUserId(email)
	if userId == "" {
		msg = "用户不存在"
		return
	}

	if err := reserveMail(clientIP, 1); err != nil {
		return false, err.Error()
	}
	token := tokenService.NewToken(userId, email, info.TokenPwd)
	if token == "" {
		return false, "db error"
	}

	// 发送邮件
	ok, msg = emailService.findPwdSendEmail(token, email)
	return
}

// 重置密码时
// 修改密码
// 先验证
func (this *PwdService) UpdatePwd(token, pwd string) (bool, string) {
	ok, msg, tokenInfo := tokenService.VerifyLinkToken(token, info.TokenPwd, info.TokenInitialPassword)
	if !ok {
		return false, msg
	}
	user := userService.GetUserInfo(tokenInfo.UserId.Hex())
	if user.UserId == "" || user.Email != tokenInfo.Email {
		return false, "verificationLinkInvalid"
	}
	query := bson.M{"_id": tokenInfo.UserId, "Email": user.Email, "Pwd": user.Pwd}
	if tokenInfo.Type == info.TokenInitialPassword {
		if user.Pwd != "" || !user.Verified {
			return false, "verificationLinkInvalid"
		}
		query["Pwd"] = ""
	}

	passwd := GenPwd(pwd)
	if passwd == "" {
		return false, "GenerateHash error"
	}

	// 修改密码之
	ok = db.UpdateByQMap(db.Users, query, bson.M{"Pwd": passwd, "Verified": true})
	if !ok {
		return false, ""
	}

	// A recovered password is a credential change too: revoke every existing
	// web session and API token before consuming the recovery token.
	sessionService.ClearUserSessions(tokenInfo.UserId.Hex())

	// 删除token
	db.Delete(db.Tokens, bson.M{"_id": tokenInfo.UserId, "Token": token, "Type": tokenInfo.Type})

	return true, ""
}
