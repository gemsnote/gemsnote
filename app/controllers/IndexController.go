package controllers

import "github.com/revel/revel"

type Index struct {
	BaseController
}

// gemsnote展示页, 没有登录的, 或已登录明确要进该页的
func (c Index) Index() revel.Result {
	c.SetUserInfo()
	c.ViewArgs["title"] = "gemsnote"
	c.SetLocale()

	return c.RenderTemplate("home/index.html")
}

// Suggestion is retained so callers of the discontinued endpoint receive 410.
func (c Index) Suggestion() revel.Result {
	return (Deprecated{c.BaseController}).Gone()
}
