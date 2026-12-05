// What the page links to. The download links point at the release ZIPs (their names come from the backend's
// release script): put the files in public/downloads/, or change these to wherever the releases are hosted.
export const SITE = {
  version: '0.7.0',
  repo: 'https://github.com/lizzary/Prism',
  downloads: {
    cpu: './downloads/Prism-0.7.0-windows-x64.zip',
    cuda: './downloads/Prism-0.7.0-windows-x64-cuda.zip',
  },
};
