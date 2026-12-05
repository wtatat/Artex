"use client";

import * as React from "react";

import {
  Background,
  BackgroundVariant,
  Controls,
  type Edge,
  Handle,
  MarkerType,
  MiniMap,
  type Node,
  type NodeProps,
  Panel,
  Position,
  ReactFlow,
  ReactFlowProvider,
  useEdgesState,
  useNodesState,
} from "@xyflow/react";
import {
  CheckCircle2Icon,
  ClipboardCheckIcon,
  DownloadIcon,
  FileArchiveIcon,
  FileCheck2Icon,
  HelpCircleIcon,
  type LucideIcon,
  PlayIcon,
  ShieldAlertIcon,
} from "lucide-react";
import { toast } from "sonner";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { ScrollArea } from "@/components/ui/scroll-area";
import { api } from "@/lib/api";
import { AuditEvidenceLink } from "@/components/audit-evidence-link";
import type { TaskAuditTraceEdge, TaskAuditTraceGraph, TaskAuditTraceNode } from "@/lib/types";
import { cn } from "@/lib/utils";

const KIND_META: Record<TaskAuditTraceNode["kind"], { label: string; icon: LucideIcon; color: string; chip: string }> =
  {
    result: { label: "Вывод", icon: FileCheck2Icon, color: "#8b5cf6", chip: "bg-violet-500" },
    check: { label: "Проверка", icon: ClipboardCheckIcon, color: "#3b82f6", chip: "bg-blue-500" },
    attempt: { label: "Запуск", icon: PlayIcon, color: "#64748b", chip: "bg-slate-500" },
    observation: { label: "Наблюдение", icon: CheckCircle2Icon, color: "#f59e0b", chip: "bg-amber-500" },
    reference: { label: "Источник", icon: FileCheck2Icon, color: "#0f766e", chip: "bg-teal-600" },
    artifact: { label: "Артефакт", icon: FileArchiveIcon, color: "#14b8a6", chip: "bg-teal-500" },
  };

const RELATION_LABELS: Record<TaskAuditTraceEdge["relation"], string> = {
  produced: "Породил вывод",
  verifies: "Относится к проверке",
  supports: "Подтверждает",
  contradicts: "Противоречит",
  hypothesis: "Гипотеза для оценки",
  source: "Исходный артефакт",
};

const RELATION_COLORS: Record<TaskAuditTraceEdge["relation"], string> = {
  produced: "#64748b",
  verifies: "#3b82f6",
  supports: "#10b981",
  contradicts: "#ef4444",
  hypothesis: "#f59e0b",
  source: "#14b8a6",
};

function observationMeta(node: TaskAuditTraceNode) {
  if (node.stance === "contradicts") return { icon: ShieldAlertIcon, chip: "bg-red-500", color: "#ef4444" };
  if (node.stance === "hypothesis") return { icon: HelpCircleIcon, chip: "bg-amber-500", color: "#f59e0b" };
  if (node.stance === "supports") return { icon: CheckCircle2Icon, chip: "bg-emerald-500", color: "#10b981" };
  return null;
}

function nodeMeta(node: TaskAuditTraceNode) {
  const observation = node.kind === "observation" ? observationMeta(node) : null;
  const base = KIND_META[node.kind];
  return observation ? { ...base, ...observation } : base;
}

type TraceFlowNode = Node<{ trace: TaskAuditTraceNode }, "trace">;

function TraceNodeCard({ data, selected }: NodeProps<TraceFlowNode>) {
  const node = data.trace;
  const meta = nodeMeta(node);
  const Icon = meta.icon;
  return (
    <div
      className={cn(
        "w-[250px] rounded-xl border-2 bg-card shadow-sm transition-colors",
        selected ? "border-primary" : "border-transparent",
      )}
    >
      <Handle type="target" position={Position.Left} className="opacity-0" />
      <div className="flex items-center gap-2 px-3 pt-3">
        <span className={cn("flex size-6 shrink-0 items-center justify-center rounded-md", meta.chip)}>
          <Icon className="size-3.5 text-white" />
        </span>
        <span className="min-w-0 flex-1 truncate font-medium text-xs">{meta.label}</span>
        {node.is_current_version && <Badge variant="secondary">Текущая</Badge>}
      </div>
      <p className="line-clamp-3 break-words px-3 pt-2 pb-3 text-muted-foreground text-xs">{node.label}</p>
      {(node.app_version || node.sha256) && (
        <p className="truncate border-t px-3 py-1.5 font-mono text-[10px] text-muted-foreground">
          {node.app_version || node.sha256}
        </p>
      )}
      <Handle type="source" position={Position.Right} className="opacity-0" />
    </div>
  );
}

const nodeTypes = { trace: TraceNodeCard };

function layoutNodes(nodes: TaskAuditTraceNode[]) {
  const layers: Record<TaskAuditTraceNode["kind"], number> = {
    artifact: 0,
    reference: 0,
    attempt: 0,
    observation: 1,
    result: 2,
    check: 3,
  };
  const columns = new Map<number, TaskAuditTraceNode[]>();
  for (const node of nodes) {
    const layer = layers[node.kind];
    const column = columns.get(layer) ?? [];
    column.push(node);
    columns.set(layer, column);
  }
  const positions = new Map<string, { x: number; y: number }>();
  for (const [layer, column] of columns) {
    column.forEach((node, index) => {
      positions.set(node.id, { x: layer * 340, y: index * 155 });
    });
  }
  return positions;
}

function formatBytes(value?: number) {
  if (value == null) return "";
  if (value < 1024) return `${value} Б`;
  if (value < 1024 * 1024) return `${(value / 1024).toFixed(1)} КиБ`;
  return `${(value / (1024 * 1024)).toFixed(1)} МиБ`;
}

function AuditTraceGraphInner({ taskId, graph }: { taskId: string; graph: TaskAuditTraceGraph }) {
  const [nodes, setNodes, onNodesChange] = useNodesState<TraceFlowNode>([]);
  const [edges, setEdges, onEdgesChange] = useEdgesState<Edge>([]);
  const [selectedNodeID, setSelectedNodeID] = React.useState<string | null>(null);
  const [selectedEdgeID, setSelectedEdgeID] = React.useState<string | null>(null);
  const nodesByID = React.useMemo(() => new Map(graph.nodes.map((node) => [node.id, node])), [graph.nodes]);
  const selectedNode = selectedNodeID ? nodesByID.get(selectedNodeID) : null;
  const selectedEdge = graph.edges.find((edge) => edge.id === selectedEdgeID) ?? null;

  React.useEffect(() => {
    const positions = layoutNodes(graph.nodes);
    setNodes(
      graph.nodes.map((node) => ({
        id: node.id,
        type: "trace",
        position: positions.get(node.id) ?? { x: 0, y: 0 },
        data: { trace: node },
        sourcePosition: Position.Right,
        targetPosition: Position.Left,
      })),
    );
    setEdges(
      graph.edges.map((edge) => {
        const color = RELATION_COLORS[edge.relation];
        return {
          id: edge.id,
          source: edge.source,
          target: edge.target,
          label: RELATION_LABELS[edge.relation],
          labelStyle: { fill: color, fontSize: 10, fontWeight: 600 },
          labelShowBg: false,
          style: { stroke: color, strokeWidth: 2, strokeOpacity: 0.65 },
          markerEnd: { type: MarkerType.ArrowClosed, color, width: 14, height: 14 },
        };
      }),
    );
    setSelectedNodeID((current) => {
      if (current && graph.nodes.some((node) => node.id === current)) return current;
      return graph.nodes.find((node) => node.kind === "result")?.id ?? graph.nodes[0]?.id ?? null;
    });
    setSelectedEdgeID(null);
  }, [graph, setNodes, setEdges]);

  const incidentEdges = React.useMemo(() => {
    if (!selectedNode) return [];
    if (selectedNode.kind === "result" && graph.result_ids.length === 1) return graph.edges;
    return graph.edges.filter((edge) => edge.source === selectedNode.id || edge.target === selectedNode.id);
  }, [graph.edges, graph.result_ids.length, selectedNode]);

  const download = async (node: TaskAuditTraceNode) => {
    if (!node.sha256) return;
    try {
      await api.downloadTaskAuditArtifact(taskId, node.sha256, node.label);
    } catch (error) {
      toast.error((error as Error).message);
    }
  };

  return (
    <div className="grid min-w-0 gap-4 xl:grid-cols-[minmax(0,1fr)_22rem]">
      <div className="h-[62vh] min-h-[420px] overflow-hidden rounded-xl border">
        <ReactFlow
          nodes={nodes}
          edges={edges}
          onNodesChange={onNodesChange}
          onEdgesChange={onEdgesChange}
          onNodeClick={(_, node) => {
            setSelectedNodeID(node.id);
            setSelectedEdgeID(null);
          }}
          onEdgeClick={(_, edge) => {
            setSelectedEdgeID(edge.id);
            setSelectedNodeID(null);
          }}
          nodeTypes={nodeTypes}
          fitView
          fitViewOptions={{ padding: 0.2 }}
          minZoom={0.08}
          proOptions={{ hideAttribution: true }}
          onlyRenderVisibleElements
        >
          <Background variant={BackgroundVariant.Dots} gap={16} size={1} />
          <Controls showInteractive={false} />
          <MiniMap
            pannable
            zoomable
            nodeColor={(node) => {
              const data = node.data as { trace?: TaskAuditTraceNode };
              return data.trace ? nodeMeta(data.trace).color : "#94a3b8";
            }}
          />
          <Panel position="top-left" className="rounded-lg border bg-background/95 p-2 text-xs shadow-sm">
            <div className="flex flex-wrap gap-2">
              {Object.entries(RELATION_LABELS).map(([relation, label]) => (
                <span key={relation} className="inline-flex items-center gap-1">
                  <span
                    className="h-0.5 w-3"
                    style={{ backgroundColor: RELATION_COLORS[relation as TaskAuditTraceEdge["relation"]] }}
                  />
                  {label}
                </span>
              ))}
            </div>
          </Panel>
        </ReactFlow>
      </div>
      <Card className="min-w-0 self-start">
        <CardHeader>
          <CardTitle className="text-sm">Основания связей</CardTitle>
          <CardDescription>Выберите узел или ребро. Каждая связь хранит отдельное обоснование.</CardDescription>
        </CardHeader>
        <CardContent>
          <ScrollArea className="max-h-[55vh] pr-3">
            {selectedEdge && (
              <div className="flex flex-col gap-3 text-sm">
                <Badge variant="outline">{RELATION_LABELS[selectedEdge.relation]}</Badge>
                <p className="break-words font-medium">
                  {nodesByID.get(selectedEdge.source)?.label} → {nodesByID.get(selectedEdge.target)?.label}
                </p>
                <div>
                  <p className="mb-1 text-muted-foreground text-xs">Основание</p>
                  <p className="whitespace-pre-wrap break-words">{selectedEdge.rationale}</p>
                </div>
              </div>
            )}
            {!selectedEdge && selectedNode && (
              <div className="flex flex-col gap-4 text-sm">
                <div>
                  <Badge variant="outline">{nodeMeta(selectedNode).label}</Badge>
                  <p className="mt-2 whitespace-pre-wrap break-words font-medium">{selectedNode.label}</p>
                </div>
                {selectedNode.run_id && (
                  <p>
                    Запуск: <code>{selectedNode.run_id}</code>
                  </p>
                )}
                {selectedNode.app_version && (
                  <p>
                    Версия: <code>{selectedNode.app_version}</code>{" "}
                    {selectedNode.is_current_version && <Badge variant="secondary">Текущая</Badge>}
                  </p>
                )}
                {selectedNode.test_role && <p>Тестовая роль: {selectedNode.test_role}</p>}
                {selectedNode.sha256 && <p className="break-all font-mono text-xs">SHA-256: {selectedNode.sha256}</p>}
                {selectedNode.evidence_ref && (
                  <AuditEvidenceLink taskId={taskId} evidence={selectedNode.evidence_ref} />
                )}
                {selectedNode.kind === "artifact" && (
                  <Button variant="outline" size="sm" onClick={() => void download(selectedNode)}>
                    <DownloadIcon /> Скачать артефакт ({formatBytes(selectedNode.size_bytes)})
                  </Button>
                )}
                <div className="flex flex-col gap-3 border-t pt-3">
                  {incidentEdges.map((edge) => (
                    <button
                      key={edge.id}
                      type="button"
                      className="rounded-md border p-2 text-left transition-colors hover:bg-accent"
                      onClick={() => {
                        setSelectedEdgeID(edge.id);
                        setSelectedNodeID(null);
                      }}
                    >
                      <span className="font-medium text-xs" style={{ color: RELATION_COLORS[edge.relation] }}>
                        {RELATION_LABELS[edge.relation]}
                      </span>
                      <span className="mt-1 block text-muted-foreground text-xs">
                        {nodesByID.get(edge.source)?.label} → {nodesByID.get(edge.target)?.label}
                      </span>
                      <span className="mt-1 block whitespace-pre-wrap break-words text-xs">{edge.rationale}</span>
                    </button>
                  ))}
                </div>
              </div>
            )}
            {!selectedEdge && !selectedNode && (
              <p className="text-muted-foreground text-sm">Нет сохранённых связей для отображения.</p>
            )}
          </ScrollArea>
        </CardContent>
      </Card>
    </div>
  );
}

export function AuditTraceGraph(props: { taskId: string; graph: TaskAuditTraceGraph }) {
  return (
    <ReactFlowProvider>
      <AuditTraceGraphInner {...props} />
    </ReactFlowProvider>
  );
}
