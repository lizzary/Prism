// Package naming defines the template vocabulary shared by gallery settings and exports.
package naming

type Segment struct {
	Type string `json:"type"`
	Text string `json:"text,omitzero"`
	Kind string `json:"kind,omitzero"`
	ID   string `json:"id,omitzero"`
}

type Key struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}
type Category struct {
	Key
	Keys []Key `json:"keys"`
}
type Catalog struct {
	Agg  []Category `json:"agg"`
	Data []Category `json:"data"`
}

type label struct{ id, en, zh string }

func (l label) localized(lang string) Key {
	if lang == "zh-CN" {
		return Key{l.id, l.zh}
	}
	return Key{l.id, l.en}
}

var (
	groupCategory = label{"group", "Groups and colour groups", "分组与颜色组"}
	fileCategory  = label{"file", "File", "文件"}
	timeCategory  = label{"time", "Import and export time", "导入与导出时间"}
	groupKeys     = []label{
		{"group.name", "Group name", "分组名称"},
		{"group.id", "Group ID", "分组 ID"},
		{"color.name", "Colour group name", "颜色组名称"},
		{"color.id", "Colour group ID", "颜色组 ID"},
	}
	extension = label{"file.ext", "Extension", "扩展名"}
	fileKeys  = []label{
		{"file.name", "Original name", "原文件名"}, extension,
		{"file.size", "Size in bytes", "文件大小字节"}, {"file.kind", "Media type", "媒体类型"},
	}
	dateKeys = []label{
		{"imported.date", "Import date", "导入日期"}, {"imported.year", "Import year", "导入年"},
		{"imported.month", "Import month", "导入月"}, {"imported.day", "Import day", "导入日"},
	}
)

func Keys(lang string) Catalog {
	category := func(l label, keys []label, extra ...label) Category {
		c := Category{Key: l.localized(lang)}
		for _, k := range keys {
			c.Keys = append(c.Keys, k.localized(lang))
		}
		for _, k := range extra {
			c.Keys = append(c.Keys, k.localized(lang))
		}
		return c
	}
	groups := category(groupCategory, groupKeys)
	return Catalog{
		Agg: []Category{
			groups,
			category(timeCategory, dateKeys,
				label{"imported.ym", "Import year–month", "导入年月"},
				label{"imported.yd", "Import year–day", "导入年日"},
				label{"imported.md", "Import month–day", "导入月日"}),
			category(fileCategory, []label{extension}),
		},
		Data: []Category{
			category(fileCategory, fileKeys),
			category(label{"attr", "Properties", "文件属性"}, []label{
				{"file.id", "File ID", "文件 ID"}, {"file.width", "Width", "宽度"}, {"file.height", "Height", "高度"},
			}),
			groups,
			category(timeCategory, dateKeys,
				label{"export.date", "Export date", "导出日期"}, label{"export.time", "Export time", "导出时间"}),
			category(label{"index", "Numbering", "文件序号"}, []label{{"index.export", "Export no.", "导出序号"}}),
		},
	}
}

var known = func() map[string]map[string]bool {
	c := Keys("en")
	m := map[string]map[string]bool{"agg": {}, "data": {}}
	for kind, categories := range map[string][]Category{"agg": c.Agg, "data": c.Data} {
		for _, category := range categories {
			for _, k := range category.Keys {
				m[kind][k.ID] = true
			}
		}
	}
	return m
}()
