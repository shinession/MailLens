# English

# The MailLens logo

![The logo in light and dark, the page header and the program icon](logo/logo-preview.png)

The logo is an **envelope loupe**: an envelope that is also a magnifying lens. The outline of the envelope is the frame of the lens, the flap is the V inside it, and the handle comes out of the lower right corner. Blue is the accent colour of the search page; amber is a warm colour that echoes the highlight of a search hit.

## Files

| File | What it is |
|---|---|
| `internal/web/static/logo.svg` | the logo in the colours for a light browser, in the header of the page |
| `internal/web/static/logo-dark.svg` | the same drawing in the colours for a dark browser. The header holds both as two `<img>` elements and the style sheet shows the one that fits the theme of the page (the page follows the system until the person picks a theme with the button of the header; the `<picture>` element that 0.1.3 used could only follow the system). |
| `internal/web/static/favicon.svg` | the icon: the logo on a blue tile, with thicker lines so that it holds at 16 px. The icon of the browser tab. |
| `cmd/maillens/icon_windows_amd64.syso` | the same icon as a Windows resource. `go build` links it into `maillens.exe`; Explorer, the task bar and shortcuts show it. Generated: do not edit. |
| `scripts/genicon` | the program that draws the icon and writes the `.syso`, with its tests |
| `docs/logo/logo-preview.png` | the picture above, made from the real files |
| `docs/logo-alternatives.md` | the other options that were drawn. It is kept in the repository only and is not in the release package. |

## Colours

| Role | Light | Dark |
|---|---|---|
| main (outline, flap) | `#2557d6` | `#6c97ff` (the `--accent` of the page) |
| glass | `#dce8ff` | `#233159` |
| handle, amber to echo the search highlight | `#f5a400` | `#ffc53d` |

The icon does not change with the setting: a tile with a vertical gradient from `#4177f7` (top) to `#1c46b6` (bottom), a white drawing, and the amber handle `#ffc53d`.

The name next to the logo is text, not a drawing: `Mail` in regular and `Lens` in bold in the accent colour, in the font of the page.

## The drawing

All numbers are in a square of 128 x 128.

- **Logo** (`logo.svg` and `logo-dark.svg`, the same drawing in two sets of colours): the outline is a rounded rectangle at x 8, y 20, 88 wide, 62 high, corner radius 15, line 11. The flap is a line through (28,41), (52,59), (76,41), line 9, round ends. The handle is a line from (86,70) to (113,97), 19 wide, round ends, drawn behind the outline.
- **Icon** (`favicon.svg`, and the program icon): a tile of 128 x 128 with corner radius 28. The outline is at x 16, y 26, 76 wide, 54 high, radius 13, line 13, and the glass inside it is white at 24 %. The flap goes through (34,47), (54,63), (74,47), line 11. The handle goes from (91,79) to (106,94), 21 wide; it starts under the outline so that its round end does not show through the glass.

Why two versions: thin lines disappear at 16 px. The logo is for 24 px and more (the header shows it at 28 px); the icon has thicker lines and a tile, and was checked at 16, 20, 24, 32 and 48 px, at their real pixels, on light and dark backgrounds: the outline, the flap and the amber handle are still there at 16 px.

Why two files for the logo: the colours are attributes of the shapes, not a style sheet inside the file. The Content-Security-Policy of the page (`default-src 'self'`) does not allow inline styles. A first version of `logo.svg` kept its colours, and its dark variant, in a `<style>` element. In Edge it was drawn correctly inside the page, but opened on its own, with the same headers as `maillens` sends, it was drawn in black. Whether the page shows such an image correctly depends on the browser (a browser may apply the policy of the image's own response to the image), and only Chromium-based browsers were available to try, so the colours are now attributes, which work in every case.

## The program icon

`go run ./scripts/genicon` draws the icon at 16, 20, 24, 32, 40, 48, 64, 128 and 256 px and writes `cmd/maillens/icon_windows_amd64.syso`: the images as PNG in an icon resource (Windows has accepted PNG in icons since Vista). The program uses the standard library only; it draws by testing sample points (8 x 8 per pixel) against the shapes.

The numbers in `scripts/genicon/main.go` and in `favicon.svg` are the same. When you change one, change the other, run the program and commit the new `.syso`. `go test ./scripts/genicon` checks the whole object file (the file header, the section header and its flags, the section symbol with its auxiliary record, the string table, the resource tree with its ordering, alignment and language, and that each of the relocations is on the address field of one data entry), that the icon group and the PNG images agree on the sizes and formats, a few pixels of the drawing, and that the committed `.syso` is what the drawing makes now (the same structural check, the group byte for byte, the images as pictures).

## Using the files

- The three SVG files are images for the page: no script, no style sheet, nothing loaded from outside. `TestLogoAndFaviconAreServedAndAreOnlyDrawings` fails when one of them gets an element that is not a plain shape (only `svg`, `title`, `defs`, `linearGradient`, `stop`, `rect` and `path` are allowed), a `style` attribute, an event attribute, a processing instruction (such as `xml-stylesheet`), a reference to another file (`href`, `@import`, or a `url()` that is not an id of the same file), or a root that is not `svg`. `TestDrawingCheckCatchesWhatCouldRunOrLoad` tries 14 such files and fails when one of them gets through.
- Do not stretch, rotate or recolour the logo. Below 24 px use the icon, not the logo. When the colours of the page change, change both logo files.

## What has been verified (2026-12-02)

- The icon: `favicon.svg` drawn by Edge and the 256 px image drawn by `scripts/genicon` differ by 0.35 of 255 per colour channel on average (0.26 % of the pixels differ by more than 24: the anti-aliasing of the edges).
- `maillens.exe` built with the `.syso`: the resource section holds 9 PNG images and the icon group, each at the address the resource tree gives (read back with `debug/pe`). Windows (`PrivateExtractIcons`) returned the 16, 24, 32, 48, 64 and 256 px images, and `ExtractAssociatedIcon` the 32 px one.
- The page in Edge, light and dark, served by a stand-in that sends the same security headers as `maillens`: the header shows the right logo file for each setting, and the browser requests the tab icon (a headless screenshot does not show the tab itself). `/static/logo.svg` and `/static/logo-dark.svg`, each opened on its own from that server, are drawn in their blue, glass and amber colours and not in black.
- Not verified: the tab icon in a real browser tab; the icon as shown by Explorer, the task bar and shortcuts; the page in browsers other than Edge and Chrome (no Firefox or Safari was available).

---

# 中文

# MailLens 标志

![浅色和深色下的标志、页头效果和程序图标](logo/logo-preview.png)

标志是一个**信封镜**：一个同时也是放大镜的信封。信封的外框就是镜框，翻盖是框里的 V，手柄从右下角伸出来。蓝色是搜索页的强调色，琥珀黄是一种呼应搜索命中高亮的暖色。

## 文件

| 文件 | 是什么 |
|---|---|
| `internal/web/static/logo.svg` | 标志，浅色浏览器用的颜色，用在页面页头 |
| `internal/web/static/logo-dark.svg` | 同一个图形，深色浏览器用的颜色。页头把两者放成两个 `<img>` 元素，样式表显示适合页面当前主题的那一个（人用页头的按钮选定主题之前，页面跟随系统；0.1.3 用的 `<picture>` 元素只能跟随系统）。 |
| `internal/web/static/favicon.svg` | 图标：蓝色底板上的标志，线条更粗，16 px 也撑得住。浏览器标签页的图标。 |
| `cmd/maillens/icon_windows_amd64.syso` | 同一个图标，做成 Windows 资源。`go build` 把它链接进 `maillens.exe`；资源管理器、任务栏和快捷方式显示的就是它。生成的文件：不要手改。 |
| `scripts/genicon` | 画出图标并写出 `.syso` 的程序，带测试 |
| `docs/logo/logo-preview.png` | 上面那张图，用真实文件做成 |
| `docs/logo-alternatives.md` | 画过的其他备选方案。只保留在仓库里，不进发布包。 |

## 颜色

| 角色 | 浅色 | 深色 |
|---|---|---|
| 主色（外框、翻盖） | `#2557d6` | `#6c97ff`（页面的 `--accent`） |
| 镜片 | `#dce8ff` | `#233159` |
| 手柄，琥珀黄，呼应搜索高亮 | `#f5a400` | `#ffc53d` |

图标不随设置变化：底板是从 `#4177f7`（上）到 `#1c46b6`（下）的竖向渐变，图形是白色，手柄是琥珀黄 `#ffc53d`。

标志旁边的名字是文字，不是图形：`Mail` 常规字重，`Lens` 加粗并用强调色，字体用页面的字体。

## 图形

所有数字都在 128 x 128 的正方形里。

- **标志**（`logo.svg` 和 `logo-dark.svg`，同一个图形、两套颜色）：外框是圆角矩形，x 8、y 20、宽 88、高 62，圆角半径 15，线宽 11。翻盖是经过 (28,41)、(52,59)、(76,41) 的折线，线宽 9，圆头。手柄是从 (86,70) 到 (113,97) 的线，宽 19，圆头，画在外框后面。
- **图标**（`favicon.svg` 和程序图标）：128 x 128 的底板，圆角半径 28。外框 x 16、y 26、宽 76、高 54，圆角半径 13，线宽 13，框里的镜片是 24 % 的白色。翻盖经过 (34,47)、(54,63)、(74,47)，线宽 11。手柄从 (91,79) 到 (106,94)，宽 21；它从外框下面开始，所以圆头不会透过镜片露出来。

为什么有两个版本：16 px 时细线会消失。标志用于 24 px 及以上（页头用 28 px）；图标线条更粗、带底板，并且在 16、20、24、32、48 px 下，按真实像素、在浅色和深色背景上检查过：16 px 时外框、翻盖和琥珀色手柄仍然都在。

为什么标志有两个文件：颜色是各个形状的属性，而不是文件里的样式表。页面的 Content-Security-Policy（`default-src 'self'`）不允许内联样式。`logo.svg` 的第一个版本把颜色以及深色变体放在一个 `<style>` 元素里：在 Edge 里，它放在页面中显示正常，但用与 `maillens` 相同的响应头单独打开时，画出来是黑色的。这样的图像在页面里能否正常显示取决于浏览器（浏览器可能把图像自己响应里的策略应用到图像上），而能试的只有基于 Chromium 的浏览器，所以现在颜色是属性，在任何情况下都能用。

## 程序图标

`go run ./scripts/genicon` 画出 16、20、24、32、40、48、64、128 和 256 px 的图标，并写出 `cmd/maillens/icon_windows_amd64.syso`：图像以 PNG 存在图标资源里（Windows 从 Vista 起接受图标里的 PNG）。程序只用标准库；它用采样点（每像素 8 x 8）去测试是否落在各个形状里来作画。

`scripts/genicon/main.go` 和 `favicon.svg` 里的数字是一样的。改了一个，另一个也要改，然后运行程序并提交新的 `.syso`。`go test ./scripts/genicon` 检查整个目标文件（文件头、节头及其标志、节符号及其辅助记录、字符串表、资源树的排序、对齐和语言，以及每个重定位都落在某一个数据项的地址字段上）、图标组和 PNG 图像在尺寸和格式上一致、绘图中的几个像素，以及已提交的 `.syso` 就是当前绘图画出来的（同样的结构检查，图标组逐字节比较，图像按图片比较）。

## 使用这些文件

- 这三个 SVG 文件是给页面用的图像：没有脚本，没有样式表，不从外部加载任何东西。`TestLogoAndFaviconAreServedAndAreOnlyDrawings` 会在其中任何一个出现下面这些东西时失败：不是普通形状的元素（只允许 `svg`、`title`、`defs`、`linearGradient`、`stop`、`rect` 和 `path`）、`style` 属性、事件属性、处理指令（例如 `xml-stylesheet`）、指向其他文件的引用（`href`、`@import`，或不是本文件内 id 的 `url()`），或者根元素不是 `svg`。`TestDrawingCheckCatchesWhatCouldRunOrLoad` 试了 14 个这样的文件，只要有一个通过检查就会失败。
- 不要拉伸、旋转或改色。24 px 以下用图标，不用标志。页面的颜色改了，两个标志文件都要改。

## 已验证的内容（2026-12-02）

- 图标：Edge 画出的 `favicon.svg` 和 `scripts/genicon` 画出的 256 px 图像，每个颜色通道平均相差 0.35（满值 255）（0.26 % 的像素相差超过 24：边缘的抗锯齿）。
- 带 `.syso` 构建的 `maillens.exe`：资源节里有 9 张 PNG 图像和图标组，每个都在资源树给出的地址上（用 `debug/pe` 读回）。Windows（`PrivateExtractIcons`）返回了 16、24、32、48、64 和 256 px 的图像，`ExtractAssociatedIcon` 返回了 32 px 的那张。
- 页面在 Edge 和 Chrome 里的浅色和深色效果，由一个发送与 `maillens` 相同安全头的替身服务器提供：页头在两种设置下都显示了正确的标志文件，浏览器也请求了标签页图标（无头截图里看不到标签页本身）。`/static/logo.svg` 和 `/static/logo-dark.svg` 各自从该服务器单独打开时，画出的是蓝色、镜片色和琥珀黄，而不是黑色。
- 未验证：标签页图标在真实浏览器标签页里的样子；图标在资源管理器、任务栏和快捷方式里的样子；页面在 Edge 和 Chrome 以外的浏览器里的样子（没有 Firefox 或 Safari 可用）。
