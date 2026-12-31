package file

import (
	"crypto/md5"
	"encoding/hex"
	"errors"
	"os"
	"path"
	"strings"
	"time"
	"unicode"

	reg "github.com/fumiama/go-registry"
	"github.com/pbnjay/memory"
	"github.com/sirupsen/logrus"

	"github.com/FloatTech/floatbox/process"
	"github.com/FloatTech/floatbox/web"
	"github.com/FloatTech/ttl"
)

const (
	originaldataurl = "https://github.com/FloatTech/zbpdata/raw/main/"
	originalwifeurl = "https://github.com/FloatTech/zbpwife/raw/main/"
	storpath        = "Control/stor.spb"
)

var (
	ErrEmptyBody   = errors.New("read body len <= 0")
	ErrInvalidPath = errors.New("invalid path")
)

var (
	// CustomDataURL 自定义 FloatTech/zbpdata 镜像地址
	CustomDataURL = originaldataurl
	// CustomWifeURL 自定义 FloatTech/zbpwife 镜像地址
	CustomWifeURL = originalwifeurl
	// SkipOriginal 直接从镜像站获取数据
	SkipOriginal = false
)

var (
	o         = process.NewOnce()
	regstor   reg.Storage
	lazycache = ttl.NewCache[string, []byte](func() time.Duration {
		d := time.Duration(memory.TotalMemory()-memory.FreeMemory()) * 60 // 1G: 1073741824 * 60 ns
		if d <= time.Second {
			return time.Second // min cache time is 1 s
		}
		return d // 1G is about 1 min
	}())
)

// GetCustomLazyData 获取自定义懒加载数据, 不进行 md5 验证, 忽略 data/Abcde/ 路径.
// 传入的 path 的前缀 data/abcde/ 将被删去
// 以便进行下载, 但保存时仍位于 data/abcde/xxx
func GetCustomLazyData(dataurl, service, datapath string) ([]byte, error) {
	p := path.Join("data", service, datapath)
	data := lazycache.Get(p)
	if data != nil {
		logrus.Debugln("[file]获取插件", service, "缓存的文件数据", p)
		return data, nil
	}
	if IsExist(p) {
		logrus.Debugln("[file]读取插件", service, "自定义缓存数据", datapath)
		return os.ReadFile(p)
	}
	u := dataurl + datapath + "?inline=true"
	logrus.Debugln("[file]插件", service, "从自定义镜像", dataurl, "下载", datapath, "链接", u)
	// 下载
	data, err := web.GetData(u)
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return nil, ErrEmptyBody
	}
	lazycache.Set(p, data)
	// 写入数据
	return data, os.WriteFile(p, data, 0644)
}

// GetLazyData 获取公用懒加载数据
// 传入的 path 的前缀 data/
// 在验证完 md5 后将被删去
// 以便进行下载, 但保存时仍位于 data/Abcde/xxx
func GetLazyData(path string, isDataMustEqual bool) (data []byte, err error) {
	if !SkipOriginal {
		t := time.NewTimer(time.Minute)
		defer t.Stop()
		ch := make(chan struct{})
		go func() {
			data, err = getLazyData(path, originaldataurl, originalwifeurl, isDataMustEqual)
			ch <- struct{}{}
		}()
		select {
		case <-t.C:
			SkipOriginal = true
		case <-ch:
			if err == nil {
				return
			}
		}
	}
	return getLazyData(path, CustomDataURL, CustomWifeURL, isDataMustEqual)
}

func getLazyData(path string, dataurl, wifeurl string, isDataMustEqual bool) ([]byte, error) {
	var data []byte
	var filemd5 [16]byte
	var ms string
	var err error

	if !unicode.IsUpper([]rune(path[5:])[0]) {
		panic("cannot get private data")
	}

	data = lazycache.Get(path)
	if data != nil {
		logrus.Debugln("[file]获取缓存的文件数据", path)
		return data, nil
	}

	u := path[5:] + "?inline=true"
	if strings.HasPrefix(path, "data/Wife/") {
		u = wifeurl + u[5:]
	} else {
		u = dataurl + u
	}

	o.Do(func() {
		localstor := "data/" + storpath
		storu := dataurl + storpath
		stordat, err := web.GetData(storu)
		if err != nil {
			logrus.Warnln("[file]获取云端md5数据库失败:", err)
			stordat, err = os.ReadFile(localstor)
			if err != nil {
				logrus.Warnln("[file]获取本地md5数据库失败:", err)
				return
			}
		}
		err = os.WriteFile(localstor, stordat, 0644)
		if err != nil {
			logrus.Warnln("[file]写入新md5数据库到", localstor, "失败:", err)
		}
		logrus.Infoln("[file]加载md5数据库...")

		regstor, err = reg.NewStorage(stordat)
		if err != nil {
			logrus.Warnln("[file]解析md5数据库失败:", err)
			return
		}
		go func() {
			for range time.NewTicker(time.Hour).C {
				stordat, err := web.GetData(storu)
				if err != nil {
					logrus.Warnln("[file]获取云端md5数据库失败:", err)
					continue
				}
				newstor, err := reg.NewStorage(stordat)
				if err != nil {
					logrus.Warnln("[file]解析云端md5数据库失败:", err)
					continue
				}
				if newstor.Md5 == regstor.Md5 {
					logrus.Infoln("[file]md5无变化")
					continue
				}
				err = os.WriteFile(localstor, stordat, 0644)
				if err != nil {
					logrus.Warnln("[file]写入新md5数据库到", localstor, "失败:", err)
				}
				regstor = newstor
			}
		}()
	})

	if regstor.Md5 == [16]byte{} {
		logrus.Warnln("[file]无法连接到md5验证服务器, 请自行确保下载文件", path, "的正确性")
	} else {
		ms, err = regstor.Get(path)
		if err != nil || len(ms) != 16 {
			logrus.Warnln("[file]获取md5失败, 请自行确保下载文件", path, "的正确性:", err)
		} else {
			copy(filemd5[:], ms)
			logrus.Debugln("[file]从验证服务器获得文件", path, "md5:", hex.EncodeToString(filemd5[:]))
		}
	}

	if IsExist(path) {
		data, err = os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		if filemd5 != [16]byte{} {
			if md5.Sum(data) == filemd5 {
				logrus.Debugln("[file]文件", path, "md5匹配, 文件已存在且为最新")
				goto ret
			} else if !isDataMustEqual {
				logrus.Warnln("[file]文件", path, "md5不匹配, 但不主动更新")
				goto ret
			}
			logrus.Debugln("[file]文件", path, "md5不匹配, 开始更新文件")
		} else {
			logrus.Warnln("[file]文件", path, "存在, 已跳过md5检查")
			goto ret
		}
	}

	// 下载
	data, err = web.GetData(u)
	if err != nil {
		return nil, err
	}
	logrus.Printf("[file]从镜像下载数据%d字节...", len(data))
	if len(data) == 0 {
		return nil, ErrEmptyBody
	}
	if filemd5 != [16]byte{} {
		if md5.Sum(data) == filemd5 {
			logrus.Debugln("[file]文件", path, "下载完成, md5匹配, 开始保存")
		} else {
			logrus.Errorln("[file]文件", path, "md5不匹配, 下载失败")
			return nil, errors.New("file md5 mismatch")
		}
	} else {
		logrus.Warnln("[file]文件", path, "下载完成, 已跳过md5检查, 开始保存")
	}
	// 写入数据
	err = os.WriteFile(path, data, 0644)
ret:
	lazycache.Set(path, data)
	return data, err
}
