package config

import (
	"bytes"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/pelletier/go-toml/v2"
)

type Config struct {
	Library struct {
		Path string `toml:"path" comment:"图库目录，使用绝对路径。"`
	} `toml:"library"`
	Server struct {
		Port        int  `toml:"port" comment:"起始端口（1–65535），占用时依次尝试最多十个端口。"`
		LAN         bool `toml:"lan" comment:"是否监听局域网，重启后生效。"`
		OpenBrowser bool `toml:"open_browser" comment:"服务启动后自动打开浏览器。"`
	} `toml:"server"`
	Security struct {
		Password          string `toml:"password" comment:"Argon2id 密码编码，留空关闭密码保护。"`
		PasswordChangedAt string `toml:"password_changed_at" comment:"上次设置密码的 RFC 3339 时间，无密码时可留空。"`
	} `toml:"security"`
	MCP struct {
		Enabled bool `toml:"enabled" comment:"是否开启 MCP 服务。"`
	} `toml:"mcp"`
	Performance struct {
		Parallelism int `toml:"parallelism" comment:"并行工作槽，0 为自动，手动范围 1–32，重启生效。"`
	} `toml:"performance"`
	Models struct {
		Sources Sources `toml:"sources" comment:"模型仓库固定版本的文件根地址，更改后重启生效。"`
	} `toml:"models"`
	Setup struct {
		Done bool `toml:"done" comment:"是否已经完成首次启动引导。"`
	} `toml:"setup"`
}

type Sources struct {
	RAM       string `toml:"ram-plus" comment:"RAM++ 权重与配套文件的根地址。"`
	RAMInt8   string `toml:"ram-plus-int8" comment:"RAM++ INT8 量化版的根地址。"`
	PixAI     string `toml:"pixai-tagger-v1" comment:"PixAI Tagger v1.0 的 ONNX 权重与标签配置文件根地址。"`
	AnimeTIMM string `toml:"animetimm-convformer-s36" comment:"AnimeTIMM 需要授权，请填写自有仓库地址。"`
	Sig224    string `toml:"siglip2-base-16-224" comment:"SigLIP 2 Base/16-224 FP16 的根地址。"`
	Sig256    string `toml:"siglip2-base" comment:"SigLIP 2 Base/16-256 的根地址。"`
	Large     string `toml:"siglip2-large" comment:"SigLIP 2 Large/16-256 的根地址。"`
}

func (s Sources) ByID() map[string]string {
	return map[string]string{
		"ram-plus": s.RAM, "ram-plus-int8": s.RAMInt8,
		"pixai-tagger-v1": s.PixAI, "animetimm-convformer-s36": s.AnimeTIMM,
		"siglip2-base-16-224": s.Sig224, "siglip2-base": s.Sig256, "siglip2-large": s.Large,
	}
}

const sig224Source = "https://huggingface.co/onnx-community/siglip2-base-patch16-224-ONNX/resolve/ba1f3b0843f24bc5417d38e19c37b287d719b2f4"

func Default(home string) Config {
	var c Config
	c.Library.Path = filepath.Join(home, "data")
	c.Server.Port = 6170
	c.Server.OpenBrowser = true
	const hf = "https://huggingface.co/"
	c.Models.Sources = Sources{
		RAM:     hf + "CannotFindObject/RAM_ONNX/resolve/6c4ca81fb841e359c043c1e8f92f62bf5c3b8c18",
		RAMInt8: hf + "anakhiu/ram-plus-onnx-int8/resolve/f5226bd4d7667a08fe475b95dcf0be66c86aa4fb",
		PixAI:   hf + "lizzary111/prism-taggers/resolve/18e3944a3c73f41505a99e9fe01a8e77589f55b1/pixai-tagger-v1",
		Sig224:  sig224Source,
		Sig256:  hf + "onnx-community/siglip2-base-patch16-256-ONNX/resolve/d1114256522a37ffa257a0a58017348ab0058db2",
		Large:   hf + "immich-app/ViT-L-16-SigLIP2-256__webli/resolve/edd49fda1295f0b4ad8bb07a3246c66f0bff340c",
	}
	return c
}

func (c Config) validate() error {
	switch {
	case !filepath.IsAbs(c.Library.Path):
		return errors.New("library.path must be absolute")
	case c.Server.Port < 1 || c.Server.Port > 65535:
		return errors.New("server.port must be between 1 and 65535")
	case c.Performance.Parallelism < 0 || c.Performance.Parallelism > 32:
		return errors.New("performance.parallelism must be between 0 and 32")
	}
	if v := c.Security.PasswordChangedAt; v != "" {
		if _, err := time.Parse(time.RFC3339, v); err != nil {
			return fmt.Errorf("security.password_changed_at: %w", err)
		}
	}
	for _, source := range c.Models.Sources.ByID() {
		if source == "" {
			continue
		}
		u, err := url.Parse(source)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return errors.New("models.sources requires HTTP(S) repository roots without credentials, query or fragment")
		}
	}
	return nil
}

func Load(home string) (Config, error) {
	c := Default(home)
	path := filepath.Join(home, "config.toml")
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return c, Save(home, c)
	}
	if err != nil {
		return c, err
	}
	if err = toml.NewDecoder(bytes.NewReader(data)).DisallowUnknownFields().Decode(&c); err != nil {
		var de *toml.DecodeError
		if errors.As(err, &de) {
			line, col := de.Position()
			return c, fmt.Errorf("%s:%d:%d: %w", path, line, col, err)
		}
		return c, fmt.Errorf("%s: %w", path, err)
	}
	// Older generated configs explicitly stored the split FP32 export.
	if c.Models.Sources.Sig224 == "https://huggingface.co/immich-app/ViT-B-16-SigLIP2__webli/resolve/5f3fc29104ebcf51e9d893af57604badd51a3ea6" {
		c.Models.Sources.Sig224 = sig224Source
	}
	return c, c.validate()
}

func Save(home string, c Config) error {
	if err := c.validate(); err != nil {
		return err
	}
	data, err := toml.Marshal(c)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(home, ".config-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(home, "config.toml"))
}
