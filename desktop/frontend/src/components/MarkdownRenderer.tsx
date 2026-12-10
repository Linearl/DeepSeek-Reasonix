import { Fragment, memo, useEffect, useMemo, useState } from "react";
import "katex/dist/katex.min.css";
import { createComponents } from "./markdownComponents";
import { hastBlockToJsx } from "../lib/hastJsx";
import type { MarkdownBlock } from "../lib/markdownPipeline";
import { getMarkdownWorkerClient } from "../lib/markdownWorkerClient";

// Markdown rendering for the STREAMING path (incremental commits of a live
// answer, tl2158): the committed prefix is parsed by the shared markdown
// worker (the same pipeline and client the history path uses) and rendered
// here through hastBlockToJsx with the same components map. History rows go
// through MarkdownHistory, which owns the transcript markdown cache and the
// block window; this component is the live, cache-less face of the same
// worker output.
//
// tl2158: the pre-worker streaming renderer ran ReactMarkdown (micromark +
// normalizeMath) synchronously on the main thread for every commit — the
// performance.longtask 1127ms source (issue #119). Parsing now happens on
// the worker thread; the main thread only converts the returned HAST blocks
// to JSX. While a parse is in flight the previous blocks stay on screen
// (one-beat latency is accepted by the task's non-goals) and the streaming
// tail after the committed prefix keeps its DOM-append fast path in
// Markdown.tsx.
//
// Latest-wins throttle: a new commit cancels the previous request only while
// it is still queued (cancelIfQueued) and never interrupts an in-flight
// worker parse — at most one queued snapshot is replaced, and the worker
// thread is never terminated mid-parse by a fast-arriving commit. A stale
// response (its commit was superseded) is dropped by the cleanup flag.
//
// file:/// hrefs and relpath:// chips survive sanitisation inside the worker
// pipeline (markdownUrlTransform / markdownImageUrlTransform), the same
// transforms the react-markdown path applied inline before tl2158.

const MarkdownRenderer = memo(function MarkdownRenderer({
  text,
  plainStatusBlocks = false,
  bare = false,
}: {
  text: string;
  plainStatusBlocks?: boolean;
  bare?: boolean;
}) {
  const components = useMemo(() => createComponents(plainStatusBlocks), [plainStatusBlocks]);
  const [blocks, setBlocks] = useState<MarkdownBlock[] | null>(null);

  useEffect(() => {
    const client = getMarkdownWorkerClient();
    let live = true;
    const handle = client.parse(text);
    handle.promise.then((result) => {
      if (!live || !result) return;
      setBlocks(result.blocks);
    }, () => {
      // Worker or pipeline failure keeps the plain-text fallback instead of
      // crashing the live row: the stream keeps committing (every commit
      // retries), and stream completion routes the final parse through
      // MarkdownHistory regardless.
    });
    return () => {
      live = false;
      // Cancel only if the request never started; an in-flight parse is
      // allowed to finish (its response is then dropped by the flag above),
      // so the worker is never terminated mid-parse by streaming commits.
      handle.cancelIfQueued();
    };
  }, [text]);

  // First paint (or after a worker failure): the raw committed text, matching
  // the lazy-mount fallback shape in Markdown.tsx — never truncated.
  const content = blocks
    ? blocks.map((block) => <Fragment key={block.key}>{hastBlockToJsx(block, components)}</Fragment>)
    : text;
  return bare ? content : <div className="md">{content}</div>;
});

export default MarkdownRenderer;
