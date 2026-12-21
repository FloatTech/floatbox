package web

import (
	"fmt"
	"io"
	"strconv"
	"strings"
	"testing"

	"github.com/fumiama/terasu/http2"
	"github.com/sirupsen/logrus"
	"github.com/tidwall/gjson"
)

func TestClientGet(t *testing.T) {
	resp, err := http2.Get("https://huggingface.co/")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	t.Log("[T] response code", resp.StatusCode)
	for k, vs := range resp.Header {
		for _, v := range vs {
			t.Log("[T] response header", k+":", v)
		}
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) == 0 {
		t.Fail()
	}
	t.Log(string(data))
}

func TestPixiv(t *testing.T) {
	logrus.SetLevel(logrus.DebugLevel)
	illust, err := works(96415148)
	if err != nil {
		t.Fatal(err)
	}
	t.Log(illust)
}

// 插画结构体
type illust struct {
	Pid         int64    `db:"pid"`
	Title       string   `db:"title"`
	Caption     string   `db:"caption"`
	Tags        string   `db:"tags"`
	ImageUrls   []string `db:"image_urls"`
	AgeLimit    string   `db:"age_limit"`
	CreatedTime string   `db:"created_time"`
	UserId      int64    `db:"user_id"`
	UserName    string   `db:"user_name"`
}

// get 返回请求数据
func get(link string) ([]byte, error) {
	return RequestDataWith(
		NewDefaultClient(), link, "GET",
		"https://www.pixiv.net/",
		"Mozilla/5.0 (Windows NT 6.1; WOW64; rv:6.0) Gecko/20100101 Firefox/6.0",
		nil,
	)
}

// works 获取插画信息
func works(id int64) (i *illust, err error) {
	data, err := get("https://www.pixiv.net/ajax/illust/" + strconv.FormatInt(id, 10))
	if err != nil {
		return nil, err
	}
	json := gjson.ParseBytes(data).Get("body")
	// 如果有"R-18"tag则判断为R-18（暂时）
	var ageLimit = "all-age"
	for _, tag := range json.Get("tags.tags.#.tag").Array() {
		if tag.Str == "R-18" {
			ageLimit = "r18"
			break
		}
	}
	// 解决json返回带html格式
	var caption = strings.ReplaceAll(json.Get("illustComment").Str, "<br />", "\n")
	if index := strings.Index(caption, "<"); index != -1 {
		caption = caption[:index]
	}
	// 解析返回插画信息
	i = &illust{}
	i.Pid = json.Get("illustId").Int()
	i.Title = json.Get("illustTitle").Str
	i.Caption = caption
	i.Tags = fmt.Sprintln(json.Get("tags.tags.#.tag").Array())
	u := strings.ReplaceAll(json.Get("urls.original").Str, "_p0.", "_p%d.")
	for j := 0; j < int(json.Get("pageCount").Int()); j++ {
		i.ImageUrls = append(i.ImageUrls, fmt.Sprintf(u, j))
	}
	i.AgeLimit = ageLimit
	i.CreatedTime = json.Get("createDate").Str
	i.UserId = json.Get("userId").Int()
	i.UserName = json.Get("userName").Str
	return i, err
}
