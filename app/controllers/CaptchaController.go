package controllers

import (
	"io"
	"net/http"

	"github.com/gemsnote/gemsnote/app/lea/captcha"
	"github.com/revel/revel"
)

// 验证码服务
type Captcha struct {
	BaseController
}

type Ca string

func (r Ca) Apply(req *revel.Request, resp *revel.Response) {
	resp.WriteHeader(http.StatusOK, "image/png")
}

func (c Captcha) Get() revel.Result {
	c.Response.ContentType = "image/png"
	image, str := captcha.Fetch()
	sessionService.SetCaptcha(c.Session.ID(), str)
	out := io.Writer(c.Response.GetWriter())
	image.WriteTo(out)

	return c.Render()
}
