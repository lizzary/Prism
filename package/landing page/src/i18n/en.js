// English (the default). Keys mirror zh.js. Words inside the product views follow the app's own dictionary.
export default {
  meta: {
    title: 'Prism · A gallery for every picture you keep',
    description: 'Prism is a local-first gallery for illustrations, AI renders and videos: groups and colour groups, search by what is in a picture, a lightbox made for looking, snapshots, and MCP for AI assistants.',
  },
  nav: {
    organize: 'Organize', look: 'Look', find: 'Find', assistants: 'Assistants', inside: 'Inside', download: 'Download',
    language: 'Language', home: 'Prism, back to the top', menu: 'Sections', github: 'Prism on GitHub',
  },

  hero: {
    title: 'Every picture, in its own light.',
    lead: 'Prism is a gallery for the illustrations, AI renders and videos you keep. Sort them into groups and colour groups, find any of them by what is in it, and look at them in a room made for looking — all on your own computer.',
    cta: 'Download for Windows',
    tour: 'Take the tour',
    meta: 'Version {version} · Windows x64 · Opens in your browser',
    painting: 'Prism’s home page is a painting that moves. Click a star.',
  },

  // the app's home page, in the hero's window
  app: {
    greeting: { morning: 'Good morning', noon: 'Good afternoon', afternoon: 'Good afternoon', evening: 'Good evening', night: 'Up late' },
    prompt: 'What would you like to look at?',
    lastViewed: 'Last viewed', position: '{n} of {total}', random: 'A random one',
    stats: '{groups} groups · {files} files · {size}', thisWeek: '{n} new this week',
    groups: 'Groups', findGroup: 'Find a group', newGroup: 'New group', files: '{n} files', updated: 'updated {when}',
    search: 'Search tags, prompts or groups', tags: 'Tags', export: 'Export', index: 'Index', stats2: 'Statistics',
    ago: { today: 'today', yesterday: 'yesterday', days: '{n} days ago' },
  },

  folders: {
    kicker: 'Why Prism',
    title: 'A folder only ever shows you a folder.',
    body: 'Pixiv bookmarks, Fanbox downloads, a night of ComfyUI renders: a collection soon spreads over dozens of folders, several levels deep, each one a yellow icon until you open it. In Prism every group shows you what is inside, and every picture is one drag away from where it belongs.',
    modes: { folders: 'Folders', prism: 'Prism' },
    path: ['Pictures', 'collections', 'sorted', '2026'],
    items: '{n} items',
    columns: { name: 'Name', modified: 'Date modified', type: 'Type' },
    folder: 'File folder',
  },

  organize: {
    kicker: 'Organize',
    title: 'Groups keep your files. Colour groups arrange them.',
    body: 'A group is where files actually live — a folder you can see into. Inside it, colour groups gather related files on soft bands of colour, one per row, two per row, or flowing on from one to the next. Give a group several sets of colour groups — by tone, by rating, by artist — and switch between them in a click.',
    points: [
      'Drag files to reorder them, or into another colour group',
      'Show a few from each colour group, or all of them',
      'Fold away what you are not looking at',
    ],
    config: 'Colour groups', layout: 'Colour group layout',
    layouts: { single: 'One per row', double: 'Two per row', mixed: 'Flowing' },
    size: 'Size', smaller: 'Smaller', larger: 'Larger', perRow: '{n} per row',
    ratio: { label: 'Proportions', natural: 'Original proportions', square: 'Square' },
    limit: { label: 'Files per colour group', all: 'All', each: '{n} each' },
    summary: '{files} files · {size}',
    fold: 'Fold', unfold: 'Unfold', showAll: 'Show all {n}', showLess: 'Back to {n}',
    noColor: 'No colour group', continued: 'Continued from the row above',
  },

  look: {
    kicker: 'Look',
    title: 'A room made for looking.',
    body: 'Open a picture and the page turns to night: the picture as large as it fits, a soft glow of its own colours around it, the controls fading away while you are still. Zoom with the wheel, play a slideshow, and read everything Prism knows about the file — down to the seed and sampler of a ComfyUI render.',
    prev: 'Previous', next: 'Next', slideshow: 'Slideshow', pause: 'Pause', zoom: 'Zoom', fit: 'Fit to the screen',
    kind: 'Picture',
    d: {
      group: 'Group', color: 'Colour group', resolution: 'Resolution', size: 'File size', created: 'Created', imported: 'Uploaded',
      tags: 'Tags', mine: 'Yours', note: 'Note', positive: 'Positive prompt', negative: 'Negative prompt', model: 'Model',
      seed: 'Seed', sampler: 'Sampler', scheduler: 'Scheduler', steps: 'Steps', cfg: 'CFG scale', denoise: 'Denoise strength',
      sure: '{n}% sure',
    },
  },

  board: {
    kicker: 'Whiteboard',
    title: 'The whole group, laid out on one table.',
    body: 'On the whiteboard every colour group is a region and every file a card. Move around, zoom in, pick up a handful and drop them into another colour group. Even with 150 colour groups, a list, a minimap and find keep each one a click away.',
    hints: { pan: 'Drag the board to move around', move: 'Drag a card into another colour group', zoom: 'Ctrl + scroll to zoom' },
    list: 'List', arrange: 'Arrange', find: 'Find on the board', back: 'Back to the centre',
    moved: { one: 'Moved {n} file to “{name}”', other: 'Moved {n} files to “{name}”' },
    left: { one: '{n} file is in no colour group now', other: '{n} files are in no colour group now' },
    undo: 'Undo', found: { one: '{n} found', other: '{n} found' }, none: 'Nothing found',
    zoomIn: 'Zoom in', zoomOut: 'Zoom out', fit: 'Show everything', noColor: 'No colour group', map: 'Press anywhere to go there',
  },

  index: {
    kicker: 'Index',
    title: 'Prism looks at every picture — on your own computer.',
    body: 'Three kinds of index, like three rays from one prism: tags from a tagging model, an image index that lets you search by meaning or by example, and the metadata inside each file, ComfyUI prompts included. Models run locally with ONNX Runtime, on the processor or an NVIDIA graphics card, and your pictures never leave your computer.',
    kinds: { tagging: 'Tags', embedding: 'Image index', metadata: 'Metadata' },
    models: { tagging: 'RAM++ · PixAI Tagger · AnimeTIMM', embedding: 'SigLIP 2 Base · Large', metadata: 'ComfyUI prompts · seed · sampler' },
    states: { done: 'Up to date', queued: 'Indexing', stale: 'Outdated', missing: 'Not indexed' },
    waiting: '{n} files waiting', upToDate: 'Up to date',
    run: 'Index {n} files', running: '{kind} · {k} of {n}', again: 'Start again',
    auto: 'Or leave it to Prism: when {n} files are waiting, it reminds you — or indexes them in the background.',
  },

  find: {
    kicker: 'Find',
    title: 'Then find any of them by what is in it.',
    body: 'One search box looks through tags, positive and negative prompts, groups and colour groups at once. Or describe the picture in your own words, or start from a picture you like.',
    placeholder: 'Search tags, prompts or groups',
    domains: { tags: 'Tags', positive: 'Positive prompt', negative: 'Negative prompt', semantic: 'Text to image', similar: 'Image to image' },
    matched: { tags: 'Tag', positive: 'Positive', negative: 'Negative', semantic: 'Text to image', similar: 'Image to image' },
    alike: '{n}% alike',
    try: 'Try',
    examples: ['blue_hair', 'night city', 'a quiet sea at dusk', 'cat', 'bad hands'],
    files: 'Files', groups: 'Groups', results: '{n} results', none: 'Nothing matches “{q}”', idle: 'Start typing to search',
    similarTo: 'Like this picture', clearImage: 'Remove picture', findSimilar: 'Find pictures like this',
  },

  assistants: {
    kicker: 'Assistants',
    title: 'Let an assistant tidy up — inside the lines you draw.',
    body: 'Prism speaks MCP, so AI assistants can search, sort and tag your gallery for you. A key opens only the groups you choose, with only the permissions you tick. Every change it makes follows the same rules as yours, and shows up in your next snapshot’s changes like any other.',
    key: 'Tidy-up assistant', scope: '2 groups and any group created later', lastUsed: 'Used just now',
    presets: { read: 'Read only', organize: 'Organize', full: 'Full access' },
    groups: { group: 'Groups', colorGroup: 'Colour groups', file: 'Files' },
    perms: {
      group: { query: 'Look up', edit: 'Edit details', delete: 'Delete' },
      colorGroup: { query: 'Look up', create: 'Create', edit: 'Edit details', delete: 'Delete' },
      file: { query: 'Look up', create: 'Add', edit: 'Edit details', delete: 'Delete' },
    },
    you: 'You', assistant: 'Assistant',
    ask: 'In Characters · SDXL, gather everything I tagged “to retouch” into a new colour group.',
    found: '{n} files tagged “to retouch”',
    created: 'Created “To retouch” with {n} files',
    denied: 'Not allowed: this key can’t create colour groups',
    doneReply: 'Done — the {n} files are now together in a colour group called “To retouch”.',
    deniedReply: 'I found the {n} files, but this key can only look. Here they are, ready for you to move.',
    replay: 'Ask again',
  },

  keep: {
    kicker: 'Keep',
    title: 'Nothing goes missing by accident.',
    body: 'Take a snapshot of the groups you choose and go back to any of them later — snapshots are kept as a Git history inside your library folder. A deleted file can be brought back for ten minutes before it goes to the Recycle Bin, and a file saved in any snapshot can always return.',
    unsaved: 'Unsaved changes', changed: '{n} groups changed', create: 'Create snapshot', creating: 'Saving…', load: 'Load',
    changes: [
      { group: 'Characters · SDXL', what: '12 files edited · cover changed' },
      { group: 'Starry nights', what: '36 files added' },
      { group: 'Colour studies', what: 'Colour groups changed' },
    ],
    snaps: ['First import', 'Before the big tidy-up', 'Sorted by tone', 'Pixiv bookmarks added'],
    newSnap: 'After this week',
    deleted: '{n} files deleted', undo: 'Undo', restored: '{n} files restored', left: '{n} min left to undo',
    clean: 'Nothing has changed since the last snapshot', again: 'Show it again', now: 'Now', files: '{n} files',
    dates: ['Aug 2', 'Sep 14', 'Oct 21', 'Nov 26', 'Today'],
  },

  stats: {
    title: 'See where the space goes.',
    body: 'Statistics split your library like light: files, previews, the database, the image index and snapshots, each in proportion. Go down to any group or colour group, find the largest files, and look back over a year of days drawn as stars.',
    parts: { files: 'Files', previews: 'Previews', database: 'Database', embedding: 'Image index', snapshots: 'Snapshots' },
    total: 'Library folder', year: 'The past year', day: '{date} · {min} min · {n} new',
    days: '{n} days with Prism', hours: '{n} hours in all', streak: 'longest run: {n} days',
    less: 'Less', more: 'More',
  },

  anywhere: {
    kicker: 'Server mode',
    title: 'Open it on any screen in the house.',
    body: 'Turn on server mode and any phone, tablet or computer on the same network can open your gallery — scan the code and it is there. Add a password when others share the network.',
    server: 'Server mode', password: 'Password login', on: 'On', off: 'Off', scan: 'Scan to open on your phone', address: 'Local network',
    offline: 'Prism is open only on its own computer', login: 'Enter your password to continue', enter: 'Enter',
  },

  inside: {
    kicker: 'Under the hood',
    title: 'One small program, built for a hundred thousand pictures.',
    body: 'Prism is a single program written in Go. SQLite holds the library, with full-text and vector search built in; FFmpeg reads video; models run on ONNX Runtime. Start prism.exe and the gallery opens in your browser — everything stays in one folder you choose.',
    numbers: [
      { value: '≈ 1 s', label: 'to open a group of 50,000 files, from the address bar to pictures on screen' },
      { value: '6.5 ms', label: 'for each check for changes, every five seconds' },
      { value: '100,000', label: 'files in the library Prism is tested with' },
    ],
    measured: 'Measured on Windows x64 in Chrome.',
    terminal: {
      pages: ['Home', 'Log', 'Tasks', 'Access', 'Help'],
      running: 'Running', up: 'up 2h 14m', here: 'This computer', lan: 'Local network', open: 'o open',
      server: 'Server mode', password: 'Password login', mcp: 'MCP service', on: 'on', keys: '2 keys',
      gallery: 'Gallery', engine: 'Engine', folder: 'Folder', size: 'Size', files: 'Files', filesN: '{n} files', groupsN: '{n} groups',
      tasks: 'Tasks', nRunning: '1 running', task: 'Index', kind: 'Tags', typeSlash: 'Type / for commands',
      hint: 'o open · c copy · / commands · ? help · q quit',
    },
  },

  download: {
    title: 'Start with one group.',
    body: 'Make a group, drop in a folder of pictures, and see them the way they were meant to be seen.',
    version: 'Version {version}',
    packages: {
      cpu: { name: 'Windows x64', body: 'For any 64-bit Windows PC. Models run on the processor.' },
      cuda: { name: 'Windows x64 · NVIDIA CUDA', body: 'Models run on an NVIDIA graphics card. Needs the NVIDIA driver, CUDA 12 and cuDNN 9.' },
    },
    get: 'Download ZIP',
    steps: ['Unzip it anywhere you can write to.', 'Run prism.exe.', 'Prism opens in your browser.'],
  },

  footer: {
    tagline: 'A local-first gallery for pictures and videos.',
    top: 'Back to the top',
    rights: '© 2026 Prism',
    source: 'Source code on GitHub',
  },

  // the sample gallery's own words (what a user would have typed)
  data: {
    groups: {
      starry: 'Starry nights', chara: 'Characters · SDXL', land: 'Landscapes', cats: 'Cats', flora: 'Flowers & still life',
      street: 'City lights', seaside: 'Seaside summer', pixel: 'Pixel art', colors: 'Colour studies', wall: 'Wallpapers · 4K',
      avatar: 'Avatar picks', inbox: 'Unsorted',
    },
    configs: { tone: 'Tone', rating: 'Rating' },
    tone: { cold: 'Cold blue', warm: 'Warm gold', violet: 'Violet haze', ink: 'Ink' },
    rating: { picks: 'Picks', keep: 'Keepers', maybe: 'Maybe', later: 'Later' },
    userTags: ['favourite', 'wallpaper', 'to retouch', 'reference', 'print', 'cover idea'],
    notes: ['The seed is a keeper — try it with another LoRA.', 'Colours to reuse in the next batch.', 'Print at A4, leave a bleed.'],
  },
};
