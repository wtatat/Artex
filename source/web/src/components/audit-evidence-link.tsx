"use client";

import * as React from "react";
import { toast } from "sonner";
import { Dialog, DialogContent, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { api } from "@/lib/api";
import type { TaskAuditEvidenceRef } from "@/lib/types";

export function AuditEvidenceLink({ taskId, evidence }: { taskId: string; evidence: TaskAuditEvidenceRef }) {
  const [detail, setDetail] = React.useState<string | null>(null);
  const label = evidence.label || evidence.ref;
  const className = "break-all text-left text-primary underline underline-offset-4";
  if (evidence.kind === "url" || evidence.kind === "finding") {
    const href =
      evidence.kind === "finding" ? `/function/findings/detail?id=${encodeURIComponent(evidence.ref)}` : evidence.ref;
    return (
      <a className={className} href={href} target="_blank" rel="noreferrer">
        {label}
      </a>
    );
  }
  async function open() {
    try {
      if (evidence.kind === "file") {
        await api.workspaceDownload(evidence.ref);
      } else {
        const saved =
          evidence.kind === "traffic"
            ? await api.trafficExchange(evidence.ref)
            : await api.auditEvidenceNode(taskId, evidence.ref);
        setDetail(JSON.stringify(saved, null, 2));
      }
    } catch (error) {
      toast.error((error as Error).message);
    }
  }
  return (
    <>
      <button className={className} onClick={() => void open()} type="button">
        {label}
      </button>
      <Dialog
        open={detail !== null}
        onOpenChange={(open) => {
          if (!open) setDetail(null);
        }}
      >
        <DialogContent className="sm:max-w-3xl">
          <DialogHeader>
            <DialogTitle>{label}</DialogTitle>
          </DialogHeader>
          <pre className="max-h-[65vh] overflow-auto whitespace-pre-wrap break-all text-xs">{detail}</pre>
        </DialogContent>
      </Dialog>
    </>
  );
}
