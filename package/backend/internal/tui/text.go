package tui

import (
	"fmt"
	"strings"
)

// copy is every string the terminal shows, in one language. The wording follows the web app.
type copy struct {
	zh bool

	pages [pageCount]string

	starting, running, stopping, unavailable string
	up                                       func(d string) string

	thisComputer, network                     string
	open, copyKey, commands, help, quit, back string
	typeSlash                                 string

	access, gallery, engine                  string
	serverMode, password, mcp                string
	on, off, onAfterRestart, offAfterRestart string
	keys                                     func(n int) string
	files                                    func(n int) string
	groups                                   func(n int) string
	counting                                 string
	size, filesLabel, notOpen                string
	webApp, webServed, webAPI                string
	webReasons                               [3]string
	gpu, cpuOnly, gpuOff                     string
	depMissing, depFailed                    string
	depNeeds                                 func(v string) string
	modelKinds                               [2]string
	inUse                                    string
	idle                                     func(d string) string

	tasks, nothingRunning, finished                                           string
	nRunning, nQueued, nTasks                                                 func(n int) string
	runningTitle, queuedTitle                                                 string
	moreGroups, moreAddresses                                                 func(n int) string
	folder, addresses, levelArg, levelList, typingHints, helpLine, confirmYes string
	inLine                                                                    func(n int) string
	taskTypes, stages                                                         map[string]string
	taskFailed, taskCanceled                                                  string
	started                                                                   func(t string) string
	moreTasks                                                                 func(n int) string
	left                                                                      func(d string) string

	log, logOpen string

	startSteps [3]string
	stopSteps  [4]string

	problems [4]string
	fix      [4]string

	// commands
	cmdDesc             map[string]string
	argDesc             map[string]string
	current             string
	unknownCmd          func(cmd string) string
	needsArg            func(cmd, args string) string
	opened, copied      func(url string) string
	lanOn, lanOff       string
	lanKept             func(on bool) string
	lanAlready          func(on bool) string
	mcpOn               func(url string) string
	mcpOffDone          string
	mcpAlready          func(on bool) string
	pwdDone, pwdAlready string
	failed              func(err string) string
	levelSet            func(level string) string
	notYet              string

	quitTitle  string
	quitBody   func(running, queued int) string
	quitKeys   string
	pwdTitle   string
	pwdBody    string
	pwdKeys    string
	forceAgain string

	levels                           [4]string
	following, latest                string
	newLines                         func(n int) string
	find, findHint                   string
	noLogs, noLogsLevel              string
	noMatch                          func(q string) string
	logHints, taskHints, accessHints string
	shown                            func(a, b int) string

	scan, lanIsOff, lanTurnOn, lanPendingOn, lanPendingOff string
	portMoved                                              func(want, got int) string
	pwdOnNote, pwdOffNote, mcpOnNote, mcpOffNote           string
	suggestPassword                                        string
	noAddresses                                            string
	wifi, wired                                            string

	helpCommands, helpKeys string
	keyHelp                [][2]string
}

var english = copy{
	pages:    [pageCount]string{"Home", "Log", "Tasks", "Access", "Help"},
	starting: "Starting", running: "Running", stopping: "Shutting down", unavailable: "Gallery unavailable",
	up:           func(d string) string { return "up " + d },
	thisComputer: "This computer", network: "Local network",
	open: "open", copyKey: "copy", commands: "commands", help: "help", quit: "quit", back: "back",
	typeSlash: "Type / for commands",

	access: "Access", gallery: "Gallery", engine: "Engine",
	serverMode: "Server mode", password: "Password login", mcp: "MCP service",
	on: "on", off: "off", onAfterRestart: "on after restart", offAfterRestart: "off after restart",
	keys:     func(n int) string { return plural(n, "key", "keys") },
	files:    func(n int) string { return plural(n, "file", "files") },
	groups:   func(n int) string { return plural(n, "group", "groups") },
	counting: "counting…", size: "Size", filesLabel: "Files", notOpen: "not open",
	webApp: "Web app", webServed: "served", webAPI: "API only",
	webReasons: [3]string{"no frontend folder", "frontend has no index.html", "frontend can’t be read"},
	gpu:        "GPU", cpuOnly: "CPU only", gpuOff: "off · CPU",
	depMissing: "missing", depFailed: "failed to load",
	depNeeds:   func(v string) string { return "needs " + v },
	modelKinds: [2]string{"Tags", "Image index"},
	inUse:      "in use",
	idle:       func(d string) string { return "idle " + d },

	tasks: "Tasks", nothingRunning: "Nothing is running", finished: "Finished",
	nRunning:     func(n int) string { return groupDigits(n) + " running" },
	nQueued:      func(n int) string { return groupDigits(n) + " queued" },
	nTasks:       func(n int) string { return plural(n, "task", "tasks") },
	runningTitle: "Running", queuedTitle: "Queued",
	moreGroups:    func(n int) string { return " +" + groupDigits(n-1) },
	moreAddresses: func(n int) string { return " +" + groupDigits(n-1) },
	folder:        "Folder", addresses: "Addresses", levelArg: "level", levelList: " (debug, info, warn, error)",
	typingHints: "↑↓ choose · Tab complete · Enter run · Esc cancel",
	helpLine:    "Type /help for commands · /quit to stop",
	confirmYes:  "Type yes to confirm.",
	inLine:      func(n int) string { return fmt.Sprintf("#%d in line", n) },
	taskTypes: map[string]string{
		"import": "Import", "upload": "Upload", "index": "Index", "reindex": "Re-index", "export": "Export",
		"model-download": "Model download", "download": "Download", "snapshot": "Create snapshot",
		"snapshot-export": "Export snapshots", "snapshot-import": "Import snapshots",
	},
	stages: map[string]string{
		"queued": "Queued", "preparing": "Preparing", "importing": "Importing", "uploading": "Uploading",
		"tagging": "Tagging", "embedding": "Building image index", "metadata": "Reading metadata",
		"copying": "Copying files", "connecting": "Connecting", "downloading": "Downloading", "verifying": "Verifying",
		"packing": "Packing", "scanning": "Finding changes", "saving": "Writing snapshot", "reading": "Reading file",
	},
	taskFailed: "failed", taskCanceled: "canceled",
	started:   func(t string) string { return "started " + t },
	moreTasks: func(n int) string { return fmt.Sprintf("+%d more", n) },
	left:      func(d string) string { return "about " + d + " left" },

	log: "Log", logOpen: "open",

	startSteps: [3]string{"Reading config.toml", "Opening the gallery", "Starting the web server"},
	stopSteps:  [4]string{"Finishing requests", "Stopping tasks", "Closing the gallery", "Unloading models"},

	problems: [4]string{
		"This folder is already open in another Prism.",
		"This database was made by an incompatible version of Prism.",
		"Prism can’t read or write this folder.",
		"The gallery couldn’t be opened.",
	},
	fix: [4]string{
		"Close the other Prism, or choose another folder in Settings → Data and backup.",
		"Open it with the Prism that made it, or choose another folder in Settings → Data and backup.",
		"Check the folder’s permissions, or choose another folder in Settings → Data and backup.",
		"Choose another folder in Settings → Data and backup.",
	},

	cmdDesc: map[string]string{
		"help": "All commands and keys", "log": "Open the log", "tasks": "Open the task list",
		"access": "Addresses, phone QR code and access", "home": "Back to the home page",
		"open": "Open Prism in your browser", "lan": "Turn server mode on or off (after restart)",
		"mcp": "Turn the MCP service on or off", "reset_pwd": "Turn off password login, sign everyone out",
		"quit": "Quit Prism",
	},
	argDesc: map[string]string{
		"lan on": "Devices on your network can open Prism", "lan off": "Only this computer",
		"mcp on": "AI assistants can connect with a key", "mcp off": "No key can connect",
		"log debug": "Everything", "log info": "Hide debug lines", "log warn": "Warnings and errors", "log error": "Errors only",
	},
	current:    "current",
	unknownCmd: func(c string) string { return "There’s no " + c + " command. Type /help to see them all." },
	needsArg:   func(c, a string) string { return c + " needs " + a },
	opened:     func(u string) string { return "Opened " + u + " in your browser" },
	copied:     func(u string) string { return "Copied " + u },
	lanOn:      "Server mode turns on when Prism restarts",
	lanOff:     "Server mode turns off when Prism restarts",
	lanKept:    func(on bool) string { return "Server mode stays " + onOff(on, "on", "off") + ", no restart needed" },
	lanAlready: func(on bool) string { return "Server mode is already " + onOff(on, "on", "off") },
	mcpOn:      func(u string) string { return "MCP service is on · " + u },
	mcpOffDone: "MCP service is off",
	mcpAlready: func(on bool) string { return "The MCP service is already " + onOff(on, "on", "off") },
	pwdDone:    "Password login is off. Every device was signed out.",
	pwdAlready: "Password login is already off",
	failed:     func(e string) string { return "That didn’t work: " + e },
	levelSet:   func(l string) string { return "Showing " + l + " and above" },
	notYet:     "Prism is still starting",

	quitTitle: "Quit Prism?",
	quitBody: func(running, queued int) string {
		var s string
		switch {
		case running > 0 && queued > 0:
			s = fmt.Sprintf("%s running and %d waiting", plural(running, "task", "tasks"), queued)
		case running > 0:
			s = plural(running, "task is", "tasks are") + " running"
		default:
			s = plural(queued, "task is", "tasks are") + " waiting"
		}
		return s + ". Quitting stops them; finished work is kept."
	},
	quitKeys:   "Enter quit · Esc stay",
	pwdTitle:   "Turn off password login?",
	pwdBody:    "Anyone who can reach Prism can open it, and every device is signed out.",
	pwdKeys:    "Enter turn off · Esc cancel",
	forceAgain: "Press Ctrl+C again to stop without waiting",

	levels:    [4]string{"Debug", "Info", "Warn", "Error"},
	following: "following", latest: "latest",
	newLines: func(n int) string { return plural(n, "new line", "new lines") },
	find:     "Find", findHint: "type to filter · Enter done · Esc clear",
	noLogs: "No log lines yet", noLogsLevel: "Nothing at this level yet",
	noMatch:  func(q string) string { return "No lines match “" + q + "”" },
	logHints: "↑↓ scroll · l level · f find · End latest", taskHints: "↑↓ scroll",
	accessHints: "↑↓ address · c copy · o open",
	shown:       func(a, b int) string { return fmt.Sprintf("%d of %d", a, b) },

	scan: "Scan with your phone", lanIsOff: "Server mode is off",
	lanTurnOn:       "Type /lan on to let your phone, tablet or another computer on this network open Prism. It takes effect after Prism restarts.",
	lanPendingOn:    "Server mode turns on when Prism restarts.",
	lanPendingOff:   "Server mode turns off when Prism restarts.",
	portMoved:       func(w, g int) string { return fmt.Sprintf("Port %d was busy, so Prism uses %d.", w, g) },
	pwdOnNote:       "/reset_pwd turns it off and signs everyone out",
	pwdOffNote:      "Turn it on in Settings → Access and security",
	mcpOnNote:       "/mcp off pauses every key",
	mcpOffNote:      "/mcp on lets AI assistants connect with a key",
	suggestPassword: "Anyone on the same network can open your gallery. Consider turning on password login as well.",
	noAddresses:     "No network connection found",
	wifi:            "Wi-Fi", wired: "Wired network",

	helpCommands: "Commands", helpKeys: "Keys",
	keyHelp: [][2]string{
		{"/", "Type a command"}, {"o", "Open Prism in your browser"}, {"c", "Copy the address"},
		{"Tab", "Next page"}, {"1–5", "Go to a page"}, {"Esc", "Back to the home page"},
		{"l", "Open the log; on the log, change the level"}, {"Shift+drag", "Select text with the mouse"}, {"q  Ctrl+C", "Quit"},
	},
}

var chinese = copy{
	zh:       true,
	pages:    [pageCount]string{"主页", "日志", "任务", "访问", "帮助"},
	starting: "启动中", running: "运行中", stopping: "正在退出", unavailable: "图库不可用",
	up:           func(d string) string { return "已运行 " + d },
	thisComputer: "本机", network: "局域网",
	open: "打开", copyKey: "复制", commands: "命令", help: "帮助", quit: "退出", back: "返回",
	typeSlash: "输入 / 使用命令",

	access: "访问", gallery: "图库", engine: "运行环境",
	serverMode: "服务器模式", password: "密码登录", mcp: "MCP 服务",
	on: "开启", off: "关闭", onAfterRestart: "重启后开启", offAfterRestart: "重启后关闭",
	keys:     func(n int) string { return fmt.Sprintf("%d 个密钥", n) },
	files:    func(n int) string { return groupDigits(n) + " 个文件" },
	groups:   func(n int) string { return fmt.Sprintf("%d 个分组", n) },
	counting: "统计中…", size: "大小", filesLabel: "文件", notOpen: "未打开",
	webApp: "网页界面", webServed: "已提供", webAPI: "仅 API",
	webReasons: [3]string{"没有 frontend 目录", "frontend 中没有 index.html", "无法读取 frontend"},
	gpu:        "显卡", cpuOnly: "仅 CPU", gpuOff: "已关闭 · CPU",
	depMissing: "缺失", depFailed: "加载失败",
	depNeeds:   func(v string) string { return "需要 " + v },
	modelKinds: [2]string{"标签", "图像索引"},
	inUse:      "使用中",
	idle:       func(d string) string { return "空闲 " + d },

	tasks: "任务", nothingRunning: "当前没有任务", finished: "已结束",
	nRunning:     func(n int) string { return groupDigits(n) + " 个进行中" },
	nQueued:      func(n int) string { return groupDigits(n) + " 个排队中" },
	nTasks:       func(n int) string { return groupDigits(n) + " 个任务" },
	runningTitle: "进行中", queuedTitle: "排队中",
	moreGroups:    func(n int) string { return " 等 " + groupDigits(n) + " 个分组" },
	moreAddresses: func(n int) string { return " 等 " + groupDigits(n) + " 个" },
	folder:        "目录", addresses: "地址", levelArg: "级别", levelList: "（debug、info、warn、error）",
	typingHints: "↑↓ 选择 · Tab 补全 · Enter 执行 · Esc 取消",
	helpLine:    "输入 /help 查看命令 · /quit 退出",
	confirmYes:  "输入 yes 确认。",
	inLine:      func(n int) string { return fmt.Sprintf("第 %d 位", n) },
	taskTypes: map[string]string{
		"import": "导入文件", "upload": "上传", "index": "索引", "reindex": "重新索引", "export": "导出",
		"model-download": "下载模型", "download": "打包下载", "snapshot": "创建快照",
		"snapshot-export": "导出快照", "snapshot-import": "导入快照",
	},
	stages: map[string]string{
		"queued": "排队中", "preparing": "准备中", "importing": "导入中", "uploading": "上传中",
		"tagging": "生成标签", "embedding": "建立图像索引", "metadata": "读取元信息",
		"copying": "复制文件", "connecting": "连接中", "downloading": "下载中", "verifying": "校验中",
		"packing": "打包中", "scanning": "检查更改", "saving": "写入快照", "reading": "读取文件",
	},
	taskFailed: "失败", taskCanceled: "已取消",
	started:   func(t string) string { return t + " 开始" },
	moreTasks: func(n int) string { return fmt.Sprintf("还有 %d 个", n) },
	left:      func(d string) string { return "约剩 " + d },

	log: "日志", logOpen: "打开",

	startSteps: [3]string{"读取 config.toml", "打开图库", "启动网页服务"},
	stopSteps:  [4]string{"等待请求完成", "停止任务", "关闭图库", "卸载模型"},

	problems: [4]string{
		"这个数据库目录已被另一个 Prism 打开。",
		"这个数据库由不兼容的 Prism 版本创建。",
		"Prism 无法读写这个目录。",
		"无法打开图库。",
	},
	fix: [4]string{
		"关闭另一个 Prism，或在 设置 → 数据与备份 中选择其他目录。",
		"用创建它的 Prism 版本打开，或在 设置 → 数据与备份 中选择其他目录。",
		"检查目录的权限，或在 设置 → 数据与备份 中选择其他目录。",
		"在 设置 → 数据与备份 中选择其他目录。",
	},

	cmdDesc: map[string]string{
		"help": "全部命令与快捷键", "log": "打开日志", "tasks": "打开任务列表",
		"access": "访问地址、手机扫码与访问设置", "home": "回到主页",
		"open": "在浏览器中打开 Prism", "lan": "开启或关闭服务器模式（重启后生效）",
		"mcp": "开启或关闭 MCP 服务", "reset_pwd": "关闭密码登录，注销所有设备",
		"quit": "退出 Prism",
	},
	argDesc: map[string]string{
		"lan on": "局域网中的设备可以打开 Prism", "lan off": "只允许本机打开",
		"mcp on": "AI 助手可以凭密钥连接", "mcp off": "所有密钥暂停使用",
		"log debug": "全部日志", "log info": "隐藏调试日志", "log warn": "警告与错误", "log error": "只看错误",
	},
	current:    "当前",
	unknownCmd: func(c string) string { return "没有 " + c + " 这个命令，输入 /help 查看全部命令" },
	needsArg:   func(c, a string) string { return c + " 后面需要 " + a },
	opened:     func(u string) string { return "已在浏览器中打开 " + u },
	copied:     func(u string) string { return "已复制 " + u },
	lanOn:      "服务器模式将在 Prism 重启后开启",
	lanOff:     "服务器模式将在 Prism 重启后关闭",
	lanKept: func(on bool) string {
		return "服务器模式保持" + onOff(on, "开启", "关闭") + "，无需重启"
	},
	lanAlready: func(on bool) string { return "服务器模式已经" + onOff(on, "开启", "关闭") },
	mcpOn:      func(u string) string { return "MCP 服务已开启 · " + u },
	mcpOffDone: "MCP 服务已关闭",
	mcpAlready: func(on bool) string { return "MCP 服务已经" + onOff(on, "开启", "关闭") },
	pwdDone:    "已关闭密码登录，所有设备都已退出登录。",
	pwdAlready: "密码登录本来就是关闭的",
	failed:     func(e string) string { return "没有成功：" + e },
	levelSet:   func(l string) string { return "显示" + l + "及以上的日志" },
	notYet:     "Prism 仍在启动",

	quitTitle: "退出 Prism？",
	quitBody: func(running, queued int) string {
		var parts []string
		if running > 0 {
			parts = append(parts, fmt.Sprintf("%d 个任务正在进行", running))
		}
		if queued > 0 {
			parts = append(parts, fmt.Sprintf("%d 个在排队", queued))
		}
		return strings.Join(parts, "，") + "。退出会停止它们，已完成的部分会保留。"
	},
	quitKeys:   "Enter 退出 · Esc 留下",
	pwdTitle:   "关闭密码登录？",
	pwdBody:    "任何能访问 Prism 的人都可以直接打开它，所有设备也会退出登录。",
	pwdKeys:    "Enter 关闭 · Esc 取消",
	forceAgain: "再按一次 Ctrl+C 立即停止，不再等待",

	levels:    [4]string{"调试", "信息", "警告", "错误"},
	following: "跟随最新", latest: "最新",
	newLines: func(n int) string { return fmt.Sprintf("%d 条新日志", n) },
	find:     "查找", findHint: "输入以筛选 · Enter 完成 · Esc 清除",
	noLogs: "还没有日志", noLogsLevel: "这个级别下还没有日志",
	noMatch:  func(q string) string { return "没有包含「" + q + "」的日志" },
	logHints: "↑↓ 滚动 · l 级别 · f 查找 · End 最新", taskHints: "↑↓ 滚动",
	accessHints: "↑↓ 切换地址 · c 复制 · o 打开",
	shown:       func(a, b int) string { return fmt.Sprintf("%d / %d", a, b) },

	scan: "用手机扫码打开", lanIsOff: "服务器模式已关闭",
	lanTurnOn:       "输入 /lan on，让同一网络中的手机、平板或其他电脑也能打开 Prism。重启 Prism 后生效。",
	lanPendingOn:    "服务器模式将在 Prism 重启后开启。",
	lanPendingOff:   "服务器模式将在 Prism 重启后关闭。",
	portMoved:       func(w, g int) string { return fmt.Sprintf("端口 %d 已被占用，Prism 使用了 %d。", w, g) },
	pwdOnNote:       "/reset_pwd 可关闭它并注销所有设备",
	pwdOffNote:      "可在 设置 → 访问与安全 中开启",
	mcpOnNote:       "/mcp off 暂停所有密钥",
	mcpOffNote:      "/mcp on 让 AI 助手凭密钥连接",
	suggestPassword: "同一网络中的其他人也能打开你的图库，建议同时开启密码登录。",
	noAddresses:     "没有找到网络连接",
	wifi:            "Wi-Fi", wired: "有线网络",

	helpCommands: "命令", helpKeys: "快捷键",
	keyHelp: [][2]string{
		{"/", "输入命令"}, {"o", "在浏览器中打开 Prism"}, {"c", "复制访问地址"},
		{"Tab", "下一页"}, {"1–5", "前往某一页"}, {"Esc", "回到主页"},
		{"l", "打开日志；在日志页切换级别"}, {"Shift+拖动", "用鼠标选择文字"}, {"q  Ctrl+C", "退出"},
	},
}

func textFor(lang string) *copy {
	if strings.HasPrefix(lang, "zh") {
		return &chinese
	}
	return &english
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return groupDigits(n) + " " + many
}

func onOff(on bool, a, b string) string {
	if on {
		return a
	}
	return b
}
