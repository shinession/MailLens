# English

# MailLens logo: the other options

For version 0.1.3 five options were drawn and compared. **E, the envelope loupe, was chosen** (see [logo.md](logo.md)). The other four are kept here for later use.

This file and the folder `logo-alternatives/` are kept in the repository only. `scripts/release.ps1` leaves them out of the release package, and stops when it finds them in it.

![The five options, light, dark and as a program icon; E is the chosen one](logo-alternatives/overview.png)

## The options

| Option | Idea | Strong | Weak | Files in `logo-alternatives/` |
|---|---|---|---|---|
| **A** Envelope + Lens | an envelope, with a magnifier laid over its lower right corner | said at a glance; holds at 16 px | the most common combination; little character | `a-envelope-lens-mark.svg`, `-mark-dark.svg`, `-tile.svg` |
| **B** Lens-M | a solid lens with an M in it: the two sides of the M are the sides of an envelope and its V is the flap | the most compact; the steadiest at 16 px | takes a second look to see the envelope | `b-lens-m-mark.svg`, `-mark-dark.svg`, `-tile.svg` |
| **C** Clip Lens | the handle of the magnifier is a paperclip: mail and attachments are searched together | tells what 0.1.2 added | the clip has detail that blurs below 24 px; there the handle is a plain one (the tile file shows that version) | `c-clip-lens-mark.svg`, `-mark-dark.svg`, `-tile.svg` |
| **S** Stamp Lens | a postage stamp with a perforated edge and an amber lens, like a highlighted search hit | the most recognisable outline | a stamp says "post" more than "mail"; less direct than an envelope | `s-stamp-lens-mark.svg`, `-mark-dark.svg` (the stamp is its own tile) |
| **E** Envelope loupe (chosen) | the envelope is itself the lens | one shape that is both an envelope and a magnifier | wide rather than square; in the first drawing the handle was too small at 16 px, which the thicker icon version fixes | see [logo.md](logo.md) |

One more idea was dropped before the comparison: a focus frame (four corners around an envelope, the camera sense of "lens"). It looks like the focus frames of Google Lens and similar apps, and its corners break into dots at 16 px.

## How they were compared

Each option was drawn in the colours of the page (blue `#2557d6`, dark mode `#6c97ff`, amber for the search highlight), and looked at in light and dark, as a program icon on a blue tile, in the header of the page and as a tab icon, and at 16, 24 and 32 px in their real pixels. At 16 px A and B held best, S was readable, C needed its plain handle and E was the weakest.

## Using one of them

The files are standalone SVG drawings for looking at and for choosing from. They are **not** ready to be served by the page as they are: they use a `<style>` element, `style` attributes and the elements `g`, `use`, `circle` and (A and S) `mask`, while the Content-Security-Policy of the page does not allow inline styles (a file like that is drawn in black when it is opened on its own) and `TestLogoAndFaviconAreServedAndAreOnlyDrawings` allows only `svg`, `title`, `defs`, `linearGradient`, `stop`, `rect` and `path` and no `style` attribute. Their main colours are variables (`--c1` to `--c6`, in the attribute `style` of the root element) and are easy to change; the exceptions are the two colours of the tile gradient in the `-tile.svg` files and the white of the highlight arc of S.

To take one:

1. Make `internal/web/static/logo.svg` (light) and `logo-dark.svg` (dark) from its `-mark.svg` and `-mark-dark.svg`, and `internal/web/static/favicon.svg` from its `-tile.svg` (S has no tile: its stamp is its own tile, `s-stamp-lens-mark.svg`). Write the colours as attributes (`fill`, `stroke`) of the shapes: no `<style>`, no `style` attribute. If a drawing needs `g`, `use`, `circle` or `mask`, add that element to `svgElements` in `internal/web/server_test.go` on purpose; they cannot run or load anything.
2. Change the drawing in `scripts/genicon/main.go` to the same numbers (with thicker lines where the small sizes need them), run `go run ./scripts/genicon` and commit the new `.syso`.
3. Update [logo.md](logo.md): the description, the colours, the numbers and what was verified.

---

# 中文

# MailLens 标志：其他备选方案

0.1.3 版画了五个方案并做了比较。**选定的是 E，信封镜**（见 [logo.md](logo.md)）。另外四个留在这里备用。

本文件和 `logo-alternatives/` 文件夹只保留在仓库里。`scripts/release.ps1` 不会把它们放进发布包，如果发现它们在包里就会中止。

![五个方案：浅色、深色和程序图标；E 是选定的](logo-alternatives/overview.png)

## 方案

| 方案 | 思路 | 优点 | 缺点 | `logo-alternatives/` 里的文件 |
|---|---|---|---|---|
| **A** 信封 + 放大镜 | 一个信封，右下角叠一个放大镜 | 一眼就懂；16 px 也撑得住 | 这个组合最常见，个性不足 | `a-envelope-lens-mark.svg`、`-mark-dark.svg`、`-tile.svg` |
| **B** M 字镜 | 实心镜片里一个 M：M 的两竖是信封的两侧，中间的 V 是翻盖 | 最紧凑；16 px 时最稳 | 要多看一眼才看出信封 | `b-lens-m-mark.svg`、`-mark-dark.svg`、`-tile.svg` |
| **C** 回形针镜 | 放大镜的手柄是回形针：邮件和附件一起搜 | 说明了 0.1.2 加了什么 | 回形针的细节在 24 px 以下会糊；那时手柄换成普通手柄（底板文件就是那个版本） | `c-clip-lens-mark.svg`、`-mark-dark.svg`、`-tile.svg` |
| **S** 邮票镜 | 带锯齿边的邮票和一个琥珀色镜片，像一条被高亮的搜索结果 | 轮廓最容易辨认 | 邮票更像"邮政"而不是"邮件"，不如信封直接 | `s-stamp-lens-mark.svg`、`-mark-dark.svg`（邮票本身就是底板） |
| **E** 信封镜（选定） | 信封本身就是镜片 | 一个形状同时是信封和放大镜 | 偏宽而不是方形；第一稿的手柄在 16 px 时太小，更粗的图标版解决了这一点 | 见 [logo.md](logo.md) |

比较之前还放弃了一个想法：取景框（信封四周四个角，取"镜头"的相机含义）。它和 Google Lens 之类应用的取景框太像，而且 16 px 时四个角会碎成点。

## 怎么比较的

每个方案都用页面的颜色画（蓝色 `#2557d6`，深色模式 `#6c97ff`，琥珀黄对应搜索高亮），并分别在浅色和深色下、作为蓝色底板上的程序图标、在页面页头里、作为标签页图标来看，还按真实像素看了 16、24 和 32 px。16 px 时 A 和 B 最稳，S 可读，C 需要换成普通手柄，E 最弱。

## 使用其中一个

这些文件是独立的 SVG 图形，用来看和用来挑选。它们**还不能**原样交给页面使用：它们用了 `<style>` 元素、`style` 属性，以及 `g`、`use`、`circle` 和（A 与 S 的）`mask` 元素，而页面的 Content-Security-Policy 不允许内联样式（这样的文件单独打开时画出来是黑色的），`TestLogoAndFaviconAreServedAndAreOnlyDrawings` 也只允许 `svg`、`title`、`defs`、`linearGradient`、`stop`、`rect` 和 `path`，不允许 `style` 属性。它们的主要颜色是变量（`--c1` 到 `--c6`，在根元素的 `style` 属性里），容易修改；例外是 `-tile.svg` 文件里底板渐变的两种颜色，以及 S 的高光弧线的白色。

要采用某一个：

1. 用它的 `-mark.svg` 和 `-mark-dark.svg` 做出 `internal/web/static/logo.svg`（浅色）和 `logo-dark.svg`（深色），用它的 `-tile.svg` 做出 `internal/web/static/favicon.svg`（S 没有底板：邮票本身就是底板，用 `s-stamp-lens-mark.svg`）。把颜色写成各个形状的属性（`fill`、`stroke`）：不要 `<style>`，不要 `style` 属性。如果图形需要 `g`、`use`、`circle` 或 `mask`，就有意识地把该元素加进 `internal/web/server_test.go` 的 `svgElements`；它们不能运行或加载任何东西。
2. 把 `scripts/genicon/main.go` 里的绘图改成同样的数字（小尺寸需要的地方线条加粗），运行 `go run ./scripts/genicon`，并提交新的 `.syso`。
3. 更新 [logo.md](logo.md)：描述、颜色、数字和已验证的内容。
