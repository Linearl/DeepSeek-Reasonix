import { lazy, Suspense } from "react";

const ViewedImage = lazy(() => import("./ViewedImage").then((module) => ({ default: module.ViewedImage })));

/** One shared chunk boundary for both transcript and read-only batch callers. */
export function ViewedImageLazy(props: { paths: string[]; tabId?: string }) {
  return <Suspense fallback={<div className="tool__viewed-image-loading" aria-hidden="true" />}>
    <ViewedImage {...props} />
  </Suspense>;
}
