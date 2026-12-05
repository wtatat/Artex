"use client";

import * as React from "react";

import { ExplorationGraph } from "@/components/exploration-graph";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { api } from "@/lib/api";
import type { Edge, TaskNode } from "@/lib/types";

import { AuditTracePanel } from "./audit-trace-panel";

export function GraphTab({ taskId, requestedResultId }: { taskId: string; requestedResultId?: string }) {
  const [mode, setMode] = React.useState<"exploration" | "trace">(requestedResultId ? "trace" : "exploration");
  const [nodes, setNodes] = React.useState<TaskNode[]>([]);
  const [edges, setEdges] = React.useState<Edge[]>([]);
  // 上一次图数据的签名:轮询拿到相同数据时跳过 setState,避免整图无谓重建(拖动时
  // 才不会被 20s 轮询打断而顿挫)。只取影响渲染的字段。
  const sigRef = React.useRef("");

  React.useEffect(() => {
    let cancelled = false;
    sigRef.current = ""; // 换任务:强制下一次刷新
    const load = () => {
      api
        .explorationGraph(taskId)
        .then((g) => {
          if (cancelled) return;
          const ns = g.nodes ?? [];
          const es = g.edges ?? [];
          const sig = JSON.stringify([
            ns.map((n) => [n.id, n.type, n.state, n.priority, n.payload]),
            es.map((e) => [e.src, e.dst, e.rel]),
          ]);
          if (sig === sigRef.current) return; // 无变化 → 不重建
          sigRef.current = sig;
          setNodes(ns);
          setEdges(es);
        })
        .catch(() => {
          /* keep last good data */
        });
    };
    load();
    const timer = setInterval(load, 20000);
    return () => {
      cancelled = true;
      clearInterval(timer);
    };
  }, [taskId]);

  React.useEffect(() => {
    if (requestedResultId) setMode("trace");
  }, [requestedResultId]);

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-wrap gap-2">
        <Button
          variant={mode === "exploration" ? "default" : "outline"}
          size="sm"
          onClick={() => setMode("exploration")}
        >
          Граф исследования
        </Button>
        <Button variant={mode === "trace" ? "default" : "outline"} size="sm" onClick={() => setMode("trace")}>
          Трассировка аудита
        </Button>
      </div>
      {mode === "exploration" ? (
        <Card>
          <CardContent className="p-0">
            <ExplorationGraph nodes={nodes} edges={edges} className="h-[72vh]" />
          </CardContent>
        </Card>
      ) : (
        <AuditTracePanel taskId={taskId} requestedResultId={requestedResultId} />
      )}
    </div>
  );
}
