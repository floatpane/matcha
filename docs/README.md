# docs

This is the source of [docs.matcha.email](https://docs.matcha.email). It's built with [VitePress](https://vitepress.dev/).

To work on it locally, run these from this directory:

```bash
npm install
npm run dev
```

`npm run build` makes the static site and fails if a page has a dead link, so run it before you open a pull request.

The pages are in `docs/`. General ones (installation, usage, configuration) sit at the top level, and there are subdirectories for features, setup guides and developer notes. Screenshots go in `docs/assets/`.

A new page doesn't show up in the sidebar until you add it to `.vitepress/config.mts`. That file also holds the site title, the navigation and the other settings. Custom styles are in `styles/`, Vue components in `components/`, and files that are served as they are in `public/`.

When you write, keep it plain. Say what something does and how to use it, in full sentences, and leave out bold text and emojis. If you rename a heading, search for links to it first, because its address changes too.
