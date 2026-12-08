// Preload the English locale dictionary for tsx unit tests.
// In production, main.tsx awaits preloadDetectedLocale() before createRoot().render(),
// keeping locales/en.ts out of the initial bundle. Unit tests render components
// synchronously without going through main.tsx, so preloading en here preserves
// synchronous test expectations with zero production bundle cost.
import { preloadLocale } from "../src/lib/i18n.tsx";

await preloadLocale("en");
