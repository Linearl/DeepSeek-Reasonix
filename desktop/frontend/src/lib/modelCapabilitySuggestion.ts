// tl2526 智能识别（纯手动按钮，无任何隐式触发）：按模型名特征给出能力勾选
// 的**预填建议**。判定权威始终是用户在能力弹窗里的勾选（capability-driven），
// 名称只是省去逐行手勾的默认值——可覆盖、可修改。刷新模型 / 启用行 / 添加
// 模型 / 打开弹窗都不得调用本函数（无隐式识别，破坏即红测试钉在
// __tests__/provider-model-output-capability.test.tsx）。
//
// 规则（用户令 20261226）：
//   名称含 image → 输入勾「文本」+ 输出勾「图片」（文本输入恒有，只记增量）
//   名称含 tts   → 输入勾「文本」+ 输出勾「音频」
//   名称含 asr   → 输入勾「音频」+ 输出勾「文本」（文本输出默认参与，只记增量）
//   其余模型 → null（零建议，调用方零改动）
// 多特征同时命中按 image > tts > asr 取第一个（一个模型一个主能力）。
export type CapabilitySuggestion = {
  outputImage?: true;
  outputAudio?: true;
  inputAudio?: true;
};

export function capabilitySuggestionForModel(model: string): CapabilitySuggestion | null {
  const lower = model.trim().toLowerCase();
  if (!lower) return null;
  if (lower.includes("image")) return { outputImage: true };
  if (lower.includes("tts")) return { outputAudio: true };
  if (lower.includes("asr")) return { inputAudio: true };
  return null;
}
