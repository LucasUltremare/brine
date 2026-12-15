# Brine Promotional Video (Remotion)

Isolated Remotion project that renders Brine's promotional video and animated logo using the app's own Graphite palette, `Sora Variable` & `JetBrains Mono Variable` typography, `cubeFaces` geometry (`ui/src/brand/color.ts`), and motion tokens (`ui/src/motion.css`).

## Compositions

- **`BrinePromo`** (`1920x1080`, `30fps`, `~49.3s`, H.264 MP4) — Full product promo:
  1. Animated `BrineCube` 3-face assembly + sequential facet glint
  2. What is Brine (Claude Code, Codex, Gemini CLI, Antigravity in isolated containers & git branches)
  3. Create a session (`New session` dialog → crystallizing session card)
  4. Orchestrate in Ask Brine (chat composer → tool cards → streamed reply)
  5. Parallel agents working (`Working` chips, shimmer activity strips, live CPU/MEM meters)
  6. Review diffs & publish PR (`Done` summary → `Open pull request` → `PR #412` published)
  7. Closing logo & tagline
- **`LogoIntro`** (`1920x1080`, `30fps`, `5.0s`) — Standalone animated logo (exported as MP4 and GIF).

## Usage

```bash
cd video
npm install
npm run studio        # Interactive Remotion Studio preview
npm run render:all    # Renders out/logo.mp4, out/logo.gif, out/brine-promo.mp4
```
