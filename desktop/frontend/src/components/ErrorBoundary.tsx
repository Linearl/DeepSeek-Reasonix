import { Component, Fragment, type ReactNode } from "react";
import { reportCrash, UI_RECOVERY_EVENT } from "../lib/crash";

// tl2030: the boundary is resettable. A crash swaps the tree for null and the
// crash overlay (a DOM-level surface, see lib/crash.ts) takes over; its
// 「恢复界面」 action broadcasts UI_RECOVERY_EVENT, which bumps `resetKey` and
// remounts the whole subtree — the same chain a fresh boot runs (bridge
// re-subscribe, tab.hydrate replay, stream cursors re-established from engine
// snapshots) while the Go engine and its background tasks keep running. The
// listener lives on the boundary itself, which stays mounted while crashed, so
// the recovery event always lands. A same-frame re-crash repaints the overlay
// through reportCrash; crash.ts withholds the restore button during the guard
// window, falling back to plain report mode (no remount loop).
export class ErrorBoundary extends Component<{ children: ReactNode }, { crashed: boolean; resetKey: number }> {
  state = { crashed: false, resetKey: 0 };

  static getDerivedStateFromError() {
    return { crashed: true };
  }

  componentDidMount() {
    window.addEventListener(UI_RECOVERY_EVENT, this.handleRecover);
  }

  componentWillUnmount() {
    window.removeEventListener(UI_RECOVERY_EVENT, this.handleRecover);
  }

  handleRecover = () => {
    this.setState((current) => ({ crashed: false, resetKey: current.resetKey + 1 }));
  };

  componentDidCatch(error: unknown, info: { componentStack?: string | null }) {
    reportCrash("react", error, info.componentStack ?? undefined);
  }

  render() {
    if (this.state.crashed) return null;
    return <Fragment key={this.state.resetKey}>{this.props.children}</Fragment>;
  }
}
