// tl2502 split the startup snapshot and the full settings builder. A field
// declaration, two hits in one builder or a commented example cannot stand in
// for a readback in the other builder.
import { readFileSync } from "node:fs";

export const settingsViews = readFileSync(new URL("../../../internal/desktop/settingsview/views.go", import.meta.url), "utf8");

function goLines(file: string): string[] {
  return readFileSync(new URL(file, import.meta.url), "utf8")
    .replace(/\/\*[\s\S]*?\*\//g, "")
    .split(/\r?\n/);
}

// Go source here is gofmt-formatted. A closing brace at the opening line's
// indentation ends this specific function or composite literal.
function block(lines: string[], opening: string): string[] {
  const start = lines.indexOf(opening);
  const indent = opening.match(/^\s*/)?.[0] ?? "";
  const end = lines.indexOf(indent + "}", start + 1);
  if (start < 0 || end < 0) throw new Error(`settings readback: cannot locate ${opening}`);
  return lines.slice(start + 1, end);
}

const flight = goLines("../../../settings_flight.go");
const settings = block(flight, "func (a *App) Settings() SettingsView {");
if (!settings.some((line) => line.trim() === "v = a.settingsViewBuild()")) {
  throw new Error("Settings() no longer calls settingsViewBuild()");
}
const builders = {
  startup: block(goLines("../../../settings_app.go"), "func (a *App) DesktopStartupSettings() (view DesktopStartupSettingsView) {"),
  full: block(block(flight, "func (a *App) settingsViewBuild() SettingsView {"), "\tv := SettingsView{"),
};

function assignedOnce(lines: string[], prefix: string, value: string): boolean {
  const assignments = lines.map((line) => line.split("//", 1)[0].trim().replace(/[ \t]+/g, " "))
    .filter((line) => line.startsWith(prefix));
  return assignments.length === 1 && assignments[0] === prefix + value;
}

export function settingsReadback(field: string, expression: string, sources = builders) {
  return {
    startup: assignedOnce(sources.startup, `view.${field} = `, expression),
    full: assignedOnce(sources.full, `${field}: `, expression + ","),
  };
}
