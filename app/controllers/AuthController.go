package controllers

import (
	"errors"
	"github.com/gemsnote/gemsnote/app/info"
	. "github.com/gemsnote/gemsnote/app/lea"
	"github.com/gemsnote/gemsnote/app/service"
	"github.com/revel/revel"
	//	"strconv"
)

// 用户登录/注销/找回密码

type Auth struct {
	BaseController
}

// --------
// 登录
func (c Auth) Login(email, from string) revel.Result {
	c.ViewArgs["title"] = c.Message("login")
	c.ViewArgs["subTitle"] = c.Message("login")
	c.ViewArgs["email"] = email
	c.ViewArgs["from"] = from
	sessionId := c.Session.ID()
	if sessionService.LoginTimesIsOver(sessionId) {
		c.ViewArgs["needCaptcha"] = true
	}

	c.SetLocale()

	return c.RenderTemplate("home/login.html")
}

// Shared login helper used by legacy server-rendered clients.
func (c Auth) doLogin(email, pwd string) revel.Result {
	sessionId := c.Session.ID()
	clientIP := ClientIP(c.Controller)
	var msg = ""

	if allowed, _ := service.LoginAttempts.Allow(email, clientIP); !allowed {
		c.Response.Status = 429
		return c.RenderJSON(info.Re{Ok: false, Msg: c.Message("tooManyAttempts")})
	}

	userInfo, err := authService.Login(email, pwd)
	if err != nil {
		// 登录错误, 则错误次数++
		service.LoginAttempts.Failure(email, clientIP)
		msg = "wrongUsernameOrPassword"
		if errors.Is(err, service.ErrUserDisabled) {
			msg = "userDisabled"
		}
	} else {
		if !c.SetSession(userInfo) {
			return c.RenderJSON(info.Re{Ok: false, Msg: c.Message("sessionCreationFailed")})
		}
		service.LoginAttempts.Success(email, clientIP)
		return c.RenderJSON(info.Re{Ok: true})
	}

	return c.RenderJSON(info.Re{Ok: false, Item: sessionService.LoginTimesIsOver(sessionId), Msg: c.Message(msg)})
}
func (c Auth) DoLogin(email, pwd string, captcha string) revel.Result {
	sessionId := c.Session.ID()
	clientIP := ClientIP(c.Controller)
	var msg = ""

	if allowed, _ := service.LoginAttempts.Allow(email, clientIP); !allowed {
		c.Response.Status = 429
		return c.RenderJSON(info.Re{Ok: false, Msg: c.Message("tooManyAttempts")})
	}

	// > 5次需要验证码, 直到登录成功
	if sessionService.LoginTimesIsOver(sessionId) && (captcha == "" || sessionService.GetCaptcha(sessionId) != captcha) {
		msg = "captchaError"
	} else {
		userInfo, err := authService.Login(email, pwd)
		if err != nil {
			// 登录错误, 则错误次数++
			service.LoginAttempts.Failure(email, clientIP)
			msg = "wrongUsernameOrPassword"
			if errors.Is(err, service.ErrUserDisabled) {
				msg = "userDisabled"
			}
			sessionService.IncrLoginTimes(sessionId)
		} else {
			if !c.SetSession(userInfo) {
				return c.RenderJSON(info.Re{Ok: false, Msg: c.Message("sessionCreationFailed")})
			}
			service.LoginAttempts.Success(email, clientIP)
			return c.RenderJSON(info.Re{Ok: true})
		}
	}

	return c.RenderJSON(info.Re{Ok: false, Item: sessionService.LoginTimesIsOver(sessionId), Msg: c.Message(msg)})
}

// 注销
func (c Auth) Logout() revel.Result {
	sessionId := c.Session.ID()
	sessionService.Clear(sessionId)
	c.ClearSession()
	return c.Redirect("/login")
}

// --------
// 找回密码
func (c Auth) FindPassword() revel.Result {
	c.SetLocale()
	c.ViewArgs["title"] = c.Message("findPassword")
	c.ViewArgs["subTitle"] = c.Message("findPassword")
	return c.RenderTemplate("home/find_password.html")
}
func (c Auth) DoFindPassword(email string) revel.Result {
	if c.Request.Method != "POST" {
		c.Response.Status = 405
		return c.RenderJSON(info.Re{Ok: false, Msg: "methodNotAllowed"})
	}
	pwdService.FindPwd(email, MailClientIP(c.Controller))
	re := info.NewRe()
	re.Ok = true
	return c.RenderJSON(re)
}

// 点击链接后, 先验证之
func (c Auth) FindPassword2(token string) revel.Result {
	c.SetLocale()
	c.ViewArgs["title"] = c.Message("findPassword")
	c.ViewArgs["subTitle"] = c.Message("findPassword")
	if token == "" {
		return c.RenderTemplate("find_password2_timeout.html")
	}
	ok, _, findPwd := tokenService.VerifyToken(token, info.TokenPwd)
	if !ok {
		return c.RenderTemplate("home/find_password2_timeout.html")
	}
	c.ViewArgs["findPwd"] = findPwd

	c.ViewArgs["title"] = c.Message("updatePassword")
	c.ViewArgs["subTitle"] = c.Message("updatePassword")

	return c.RenderTemplate("home/find_password2.html")
}

// 找回密码修改密码
func (c Auth) FindPasswordUpdate(token, pwd string) revel.Result {
	re := info.NewRe()

	if re.Ok, re.Msg = Vd("password", pwd); !re.Ok {
		return c.RenderRe(re)
	}

	// 修改之
	re.Ok, re.Msg = pwdService.UpdatePwd(token, pwd)
	return c.RenderRe(re)
}
