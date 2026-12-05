// 简体中文。键与 en.js 一致；产品界面里的用词与应用自身的词典相同。
// `kai` 中的句子以霞鹜文楷排出（scripts/fonts.mjs 只为这些字生成文楷子集）。
const kai = {
  hero: '让每一张图，\n都有自己的光。',
  download: '从一个分组开始。',
};

export default {
  kai,
  meta: {
    title: 'Prism · 为你收藏的每一张图',
    description: 'Prism 是一个本地优先的图片与视频图库：分组与颜色组、按画面内容搜索、专为欣赏而做的灯箱、快照备份，并可通过 MCP 接入 AI 助手。',
  },
  nav: {
    organize: '整理', look: '欣赏', find: '查找', assistants: 'AI 助手', inside: '技术', download: '下载',
    language: '语言', home: 'Prism，回到顶部', menu: '章节', github: 'GitHub 上的 Prism',
  },

  hero: {
    title: kai.hero,
    lead: 'Prism 是为你收藏的插画、AI 生成图与视频而做的图库。用分组和颜色组整理，按画面里的内容找到任意一张，在专为欣赏而做的界面里慢慢看——一切都在你自己的电脑上。',
    cta: '下载 Windows 版',
    tour: '看看它的样子',
    meta: '{version} 版 · Windows x64 · 在浏览器中使用',
    painting: 'Prism 的首页是一幅会动的画。点一下星星试试。',
  },

  app: {
    greeting: { morning: '早上好', noon: '中午好', afternoon: '下午好', evening: '晚上好', night: '夜深了' },
    prompt: '要看点什么？',
    lastViewed: '上次浏览', position: '第 {n} 张，共 {total} 张', random: '随机一张',
    stats: '{groups} 个分组 · {files} 个文件 · {size}', thisWeek: '本周新增 {n} 个',
    groups: '分组', findGroup: '查找分组', newGroup: '新增分组', files: '{n} 个文件', updated: '{when}更新',
    search: '搜索标签、提示词或分组', tags: '标签', export: '导出', index: '索引', stats2: '统计',
    ago: { today: '今天', yesterday: '昨天', days: '{n} 天前' },
  },

  folders: {
    kicker: '为什么是 Prism',
    title: '文件夹只会给你看一个文件夹。',
    body: 'Pixiv 收藏、Fanbox 下载、一整晚的 ComfyUI 出图——收藏很快就散落在几十个文件夹里，层层嵌套，不点开，每个都只是一个黄色图标。在 Prism 里，每个分组直接让你看见里面的图，每张图离它该在的位置只差一次拖动。',
    modes: { folders: '文件夹', prism: 'Prism' },
    path: ['图片', '收藏', '已整理', '2026'],
    items: '{n} 个项目',
    columns: { name: '名称', modified: '修改日期', type: '类型' },
    folder: '文件夹',
  },

  organize: {
    kicker: '整理',
    title: '分组用来存放，颜色组用来编排。',
    body: '分组是文件真正的归档处——一个看得见里面的文件夹。分组里，颜色组把相关的文件聚在一片柔和的颜色上，可以单行、双行，也可以一组接一组地混合排列。一个分组可以有好几套颜色组——按色调、按评分、按画师——一键切换。',
    points: [
      '拖动文件调整顺序，或拖进另一个颜色组',
      '每个颜色组只展示几张，或者全部展开',
      '暂时不看的颜色组可以收起',
    ],
    config: '颜色组', layout: '颜色组排版',
    layouts: { single: '单行', double: '双行', mixed: '混合排列' },
    size: '尺寸', smaller: '缩小', larger: '放大', perRow: '每行 {n} 个',
    ratio: { label: '比例', natural: '原始比例', square: '方形' },
    limit: { label: '每组展示数量', all: '全部', each: '{n} 个/组' },
    summary: '{files} 个文件 · {size}',
    fold: '收起', unfold: '展开', showAll: '展开全部 {n} 个', showLess: '收回到 {n} 个',
    noColor: '未归入颜色组', continued: '接上一行',
  },

  look: {
    kicker: '欣赏',
    title: '一个专为欣赏而做的房间。',
    body: '打开一张图，页面便暗成夜色：图片以能放下的最大尺寸展示，四周是它自身颜色的微光，指针静止时控件悄悄隐去。滚轮缩放、播放幻灯片，还能查看 Prism 知道的关于它的一切——直到 ComfyUI 出图的种子与采样器。',
    prev: '上一个', next: '下一个', slideshow: '幻灯片', pause: '暂停', zoom: '缩放', fit: '适应屏幕',
    kind: '图片',
    d: {
      group: '分组', color: '颜色组', resolution: '分辨率', size: '文件大小', created: '创建日期', imported: '上传日期',
      tags: '标签', mine: '你添加的', note: '备注', positive: '正向提示词', negative: '负向提示词', model: '模型',
      seed: '种子', sampler: '采样器', scheduler: '调度器', steps: '步数', cfg: 'CFG 比例', denoise: '降噪强度',
      sure: '置信度 {n}%',
    },
  },

  board: {
    kicker: '白板',
    title: '把整个分组摊在一张桌子上。',
    body: '白板上，每个颜色组是一块区域，每个文件是一张小卡。四处移动、放大细看，拿起一把小卡，放进另一个颜色组。即使有 150 个颜色组，列表、小地图和查找也能让你一下找到任意一个。',
    hints: { pan: '拖动白板四处移动', move: '把小卡拖进另一个颜色组', zoom: 'Ctrl + 滚轮缩放' },
    list: '列表', arrange: '整理', find: '在白板上查找', back: '回到中心',
    moved: '已将 {n} 个文件移到“{name}”',
    left: '{n} 个文件已移出所有颜色组',
    undo: '撤销', found: '找到 {n} 个', none: '没有找到',
    zoomIn: '放大', zoomOut: '缩小', fit: '显示全部', noColor: '未归入颜色组', map: '点击任意位置前往',
  },

  index: {
    kicker: '索引',
    title: 'Prism 会看过每一张图——就在你的电脑上。',
    body: '三类索引，就像一个棱镜散出的三道光：标签模型给出的标签、能按语义或按例图查找的图像索引，以及文件里自带的元信息（包括 ComfyUI 提示词）。模型通过 ONNX Runtime 在本机运行，可用处理器或 NVIDIA 显卡，你的图片从不离开你的电脑。',
    kinds: { tagging: '标签', embedding: '图像索引', metadata: '元信息' },
    models: { tagging: 'RAM++ · PixAI Tagger · AnimeTIMM', embedding: 'SigLIP 2 Base · Large', metadata: 'ComfyUI 提示词 · 种子 · 采样器' },
    states: { done: '最新', queued: '索引中', stale: '已过期', missing: '未索引' },
    waiting: '{n} 个文件等待索引', upToDate: '全部最新',
    run: '索引 {n} 个文件', running: '{kind} · 第 {k} 个，共 {n} 个', again: '重新开始',
    auto: '也可以交给 Prism：等待索引的文件达到 {n} 个时提醒你，或者直接在后台索引。',
  },

  find: {
    kicker: '查找',
    title: '然后，按画面里的内容找到任意一张。',
    body: '一个搜索框，同时查找标签、正向与负向提示词、分组和颜色组。也可以用自己的话描述那张图，或者从一张喜欢的图出发。',
    placeholder: '搜索标签、提示词或分组',
    domains: { tags: '标签', positive: '正向提示词', negative: '负向提示词', semantic: '以文搜图', similar: '以图搜图' },
    matched: { tags: '标签', positive: '正向', negative: '负向', semantic: '以文搜图', similar: '以图搜图' },
    alike: '相似度 {n}%',
    try: '试试',
    examples: ['blue_hair', '夜晚的城市', '黄昏时安静的海', 'cat', 'bad hands'],
    files: '文件', groups: '分组', results: '{n} 个结果', none: '没有与“{q}”匹配的内容', idle: '输入以开始搜索',
    similarTo: '与这张图相似', clearImage: '移除图片', findSimilar: '查找与它相似的图',
  },

  assistants: {
    kicker: 'AI 助手',
    title: '让 AI 助手帮你整理——只在你划定的范围里。',
    body: 'Prism 支持 MCP，AI 助手可以替你搜索、整理、打标签。每个密钥只能打开你选中的分组，只拥有你勾选的权限。它做的每一处修改都和你自己的修改遵循同样的规则，也会像其他更改一样出现在下一次快照里。',
    key: '整理助手', scope: '2 个分组，以及之后新建的分组', lastUsed: '刚刚使用过',
    presets: { read: '只读', organize: '整理', full: '完全访问' },
    groups: { group: '分组', colorGroup: '颜色组', file: '文件' },
    perms: {
      group: { query: '查询', edit: '修改信息', delete: '删除' },
      colorGroup: { query: '查看', create: '创建', edit: '修改信息', delete: '删除' },
      file: { query: '查询', create: '添加', edit: '修改信息', delete: '删除' },
    },
    you: '你', assistant: '助手',
    ask: '把“SDXL 角色立绘”里我标了“待修”的图，都放进一个新的颜色组。',
    found: '找到 {n} 个标有“待修”的文件',
    created: '已新建颜色组“待修”，放入 {n} 个文件',
    denied: '不允许：这个密钥不能创建颜色组',
    doneReply: '好了——这 {n} 个文件现在都在名为“待修”的颜色组里。',
    deniedReply: '我找到了这 {n} 个文件，但这个密钥只能查看。都列在这里了，你可以自己移动它们。',
    replay: '再问一次',
  },

  keep: {
    kicker: '备份',
    title: '没有什么会被意外弄丢。',
    body: '为选中的分组创建快照，之后随时回到其中任意一个——快照以 Git 历史的形式保存在图库目录里。删除的文件 10 分钟内可以撤销，之后才进入系统回收站；被任何一个快照保存过的文件，总能找回来。',
    unsaved: '尚未保存的更改', changed: '{n} 个分组有更改', create: '创建快照', creating: '正在保存…', load: '载入',
    changes: [
      { group: 'SDXL 角色立绘', what: '修改了 12 个文件 · 更换了封面' },
      { group: '星空与夜景', what: '新增 36 个文件' },
      { group: '配色参考', what: '颜色组有更改' },
    ],
    snaps: ['第一次导入', '大整理之前', '按色调分好', '加入了 Pixiv 收藏'],
    newSnap: '这周之后',
    deleted: '已删除 {n} 个文件', undo: '撤销', restored: '已恢复 {n} 个文件', left: '还可在 {n} 分钟内撤销',
    clean: '自上次快照以来没有更改', again: '再看一次', now: '现在', files: '{n} 个文件',
    dates: ['8月2日', '9月14日', '10月21日', '11月26日', '今天'],
  },

  stats: {
    title: '看清空间花在了哪里。',
    body: '统计页像分光一样拆开你的图库：文件、预览图、数据库、图像索引与快照，各占多少一目了然。可以一路看到任意分组和颜色组，找出最大的文件，再回看过去一年里化作星星的每一天。',
    parts: { files: '文件', previews: '预览图', database: '数据库', embedding: '图像索引', snapshots: '快照' },
    total: '图库目录', year: '过去一年', day: '{date} · {min} 分钟 · 新增 {n} 个',
    days: '用了 Prism 的 {n} 天', hours: '共 {n} 小时', streak: '最长连续 {n} 天',
    less: '少', more: '多',
  },

  anywhere: {
    kicker: '服务端模式',
    title: '家里的任何屏幕都能打开。',
    body: '开启服务端模式，同一网络里的手机、平板或电脑都能打开你的图库——扫一下二维码就行。和别人共用网络时，再加上密码。',
    server: '服务端模式', password: '密码登录', on: '已开启', off: '已关闭', scan: '用手机扫码打开', address: '局域网',
    offline: 'Prism 目前只在本机打开', login: '输入密码以继续', enter: '进入',
  },

  inside: {
    kicker: '技术',
    title: '一个小小的程序，为十万张图而造。',
    body: 'Prism 是一个用 Go 写成的独立程序。SQLite 保存图库，自带全文检索与向量检索；FFmpeg 读取视频；模型运行在 ONNX Runtime 上。启动 prism.exe，图库就在浏览器里打开——所有东西都放在你选定的一个文件夹里。',
    numbers: [
      { value: '约 1 秒', label: '打开一个有 5 万个文件的分组，从地址栏到图片出现在屏幕上' },
      { value: '6.5 毫秒', label: '每 5 秒一次的变化检查，每次所需的时间' },
      { value: '100,000', label: 'Prism 测试所用图库的文件数' },
    ],
    measured: '在 Windows x64 的 Chrome 中实测。',
    terminal: {
      pages: ['主页', '日志', '任务', '访问', '帮助'],
      running: '运行中', up: '已运行 2 小时 14 分', here: '本机', lan: '局域网', open: 'o 打开',
      server: '服务器模式', password: '密码登录', mcp: 'MCP 服务', on: '开启', keys: '2 个密钥',
      gallery: '图库', engine: '运行环境', folder: '目录', size: '大小', files: '文件', filesN: '{n} 个文件', groupsN: '{n} 个分组',
      tasks: '任务', nRunning: '1 个进行中', task: '索引', kind: '标签', typeSlash: '输入 / 使用命令',
      hint: 'o 打开 · c 复制 · / 命令 · ? 帮助 · q 退出',
    },
  },

  download: {
    title: kai.download,
    body: '新建一个分组，拖进一整个文件夹的图，用它们本该被看到的方式去看。',
    version: '{version} 版',
    packages: {
      cpu: { name: 'Windows x64', body: '适用于任何 64 位 Windows 电脑，模型在处理器上运行。' },
      cuda: { name: 'Windows x64 · NVIDIA CUDA', body: '模型在 NVIDIA 显卡上运行，需要 NVIDIA 驱动、CUDA 12 与 cuDNN 9。' },
    },
    get: '下载 ZIP',
    steps: ['解压到任意可以写入的位置。', '运行 prism.exe。', 'Prism 会在浏览器中打开。'],
  },

  footer: {
    tagline: '一个本地优先的图片与视频图库。',
    top: '回到顶部',
    rights: '© 2026 Prism',
    source: 'GitHub 上的源代码',
  },

  data: {
    groups: {
      starry: '星空与夜景', chara: 'SDXL 角色立绘', land: 'Pixiv 收藏 · 风景', cats: '猫', flora: '花与静物',
      street: '城市与街景', seaside: '海边的夏天', pixel: '像素风', colors: '配色参考', wall: '壁纸 · 4K',
      avatar: '头像候选', inbox: '未整理',
    },
    configs: { tone: '色调', rating: '评分' },
    tone: { cold: '冷蓝', warm: '暖金', violet: '紫雾', ink: '墨色' },
    rating: { picks: '精选', keep: '可用', maybe: '待定', later: '稍后再看' },
    userTags: ['喜欢', '壁纸候选', '待修', '参考', '打印', '可做封面'],
    notes: ['这个种子不错，换个 LoRA 再试试。', '这一张的配色可以用到下一组里。', '准备打印 A4 尺寸，记得留出血。'],
  },
};
