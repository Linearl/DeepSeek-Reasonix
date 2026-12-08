// Lightweight localStorage preference reader for generative ambient music (tl2115).
// Allows App.tsx to check whether ambient music is opted-in without statically
// pulling the WebAudio synthesizer engine into the initial shell bundle.

export type GenerativePreset = "off" | "classic" | "ethereal" | "digital" | "retro";

const PRESET_KEY = "generativeMusicPreset";

export function getGenerativePreset(): GenerativePreset {
  if (typeof localStorage === "undefined") return "off";
  const val = localStorage.getItem(PRESET_KEY);
  if (val === "off" || val === "classic" || val === "ethereal" || val === "digital" || val === "retro") return val;
  return "off";
}

export function setGenerativePreset(pref: GenerativePreset): void {
  if (typeof localStorage !== "undefined") {
    localStorage.setItem(PRESET_KEY, pref);
  }
}

export function isGenerativeMusicEnabled(): boolean {
  return getGenerativePreset() !== "off";
}
