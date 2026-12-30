import remarkGfm from "remark-gfm";
import type { PluggableList } from "unified";
import remarkMath from "remark-math";
import { remarkMathPolicy } from "./remarkMathPolicy";
import { remarkEmptyLinkTargets, remarkLocalPathLinks } from "./localPathLinks";

// One shared parser policy keeps live Markdown and session exports identical.
// singleTilde:false —— GFM 默认把 `~a~` 也当删除线，中文时间区间写法
// 「2.0~28.3s vs 15.9~29.6s」两个 ~ 会被配对划掉中间文本（tl2175 判例）；
// 删除线只认 `~~text~~`（zcode 同款处置，disableSingleTilde）。
// 传法是 unified 元组 [attacher, options]——remarkGfm 本身是 attacher 非工厂。
export const reasonixRemarkPlugins: PluggableList = [
  [remarkGfm, { singleTilde: false }],
  remarkMath,
  remarkMathPolicy,
  remarkLocalPathLinks,
  // tl2573：`[标题]()` 的明确空目标在 URL 清洗前打标（清洗后空串与被拦截
  // 协议不可区分）。流式与历史共用同一解析链，两条路径表现一致。
  remarkEmptyLinkTargets,
];
export { reasonixRehypePlugins } from "./rehypeReasonixKatex";
