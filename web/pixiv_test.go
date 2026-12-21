package web

import (
	"os"
	"testing"
)

func TestRandomPixivWork(t *testing.T) {
	work, err := RandomPixivWork()
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("Title=%q Caption=%q", work.Title, work.Caption)
	t.Logf("Image: url=%s ext=%s size=%d", work.Image.URL, work.Image.Ext, work.Image.Size)
	if len(work.Image.Data) == 0 {
		t.Error("image data is empty")
	}
	os.WriteFile("TestRandomPixivWork.png", work.Image.Data, 0644)
	for _, w := range work.Warnings {
		t.Log("[warn]", w)
	}
}

func TestPixivFetchImage(t *testing.T) {
	// 使用 pixivision 页面上已验证可下载的官方图片直链
	img, err := PixivFetchImage("https://i.pximg.net/imgaz/upload/20261217/593816689.jpg")
	if err != nil {
		t.Skipf("network may block pixiv CDN: %v", err)
	}
	t.Logf("url=%s ext=%s size=%d", img.URL, img.Ext, img.Size)
	if len(img.Data) == 0 {
		t.Error("image data is empty")
	}
	if !isImageMagic(img.Data) {
		t.Error("downloaded data is not a valid image")
	}
}
