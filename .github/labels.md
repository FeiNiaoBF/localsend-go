# 标签

只按类别分，五个。状态不进标签，open 与 closed 就是状态。

| 标签 | 用途 |
| --- | --- |
| `bug` | 行为与文档声称的不符 |
| `feat` | 新增对外能力 |
| `debt` | 结构问题，外部行为不变 |
| `unverified` | 文档声称支持，从未实测 |
| `docs` | 只产出理解或文档 |

判据是外部能不能观察到变化。观察得到是 `feat`，观察不到是 `debt`。

## 建齐这些标签

```powershell
gh label create feat --color "1d76db" --description "New outward capability"
gh label create debt --color "c5def5" --description "Structure problem, outside unchanged"
gh label create unverified --color "fbca04" --description "Claimed in docs, never measured"
gh label create docs --color "0075ca" --description "Only produces understanding or documentation"
gh label edit bug --color "d73a4a" --description "Behavior differs from what the docs claim"
```

GitHub 自带的 `good first issue`、`help wanted`、`wontfix`、`duplicate`、`invalid`、`question`、`accessibility` 一律删除。单人项目用不上，留着只会让人在选标签时犹豫。

## 模板与标签的对应

`.github/ISSUE_TEMPLATE/` 下四张表单各自绑定一个标签，网页开 issue 时自动带上。

| 模板 | 标签 | 标题前缀 |
| --- | --- | --- |
| `01-bug.yml` | `bug` | `fix:` |
| `02-feature.yml` | `feat` | `feat:` |
| `03-unverified.yml` | `unverified` | `verify:` |
| `04-debt.yml` | `debt` | `refactor:` |

`docs` 没有独立模板，用四字段：现象 / 现状 / 验收 / 关联。
