"use client";

// Audit export button — downloads a tamper-evident snapshot of the full audit
// trail. The exported JSON carries a SHA-256 integrity hash over the records:
// anyone can recompute it to prove the trail wasn't altered after export. This
// is the "hand the auditor a verifiable file" governance gesture.

import { useState } from "react";
import { exportAudit } from "@/lib/actions";
import { Button } from "@/components/ui/button";
import { Download, Loader2, Check } from "lucide-react";

export function ExportAuditButton() {
  const [loading, setLoading] = useState(false);
  const [done, setDone] = useState(false);

  async function onExport() {
    setLoading(true);
    try {
      const snapshot = await exportAudit();
      const blob = new Blob([JSON.stringify(snapshot, null, 2)], {
        type: "application/json",
      });
      const url = URL.createObjectURL(blob);
      const a = document.createElement("a");
      const stamp = snapshot.generated_at.replace(/[:.]/g, "-");
      a.href = url;
      a.download = `sentinel-audit-${stamp}.json`;
      document.body.appendChild(a);
      a.click();
      a.remove();
      URL.revokeObjectURL(url);
      setDone(true);
      setTimeout(() => setDone(false), 2500);
    } finally {
      setLoading(false);
    }
  }

  return (
    <Button variant="outline" size="sm" onClick={onExport} disabled={loading}>
      {loading ? (
        <Loader2 className="size-3.5 animate-spin" />
      ) : done ? (
        <Check className="size-3.5 text-emerald-600" />
      ) : (
        <Download className="size-3.5" />
      )}
      {done ? "Exported" : "Export trail"}
    </Button>
  );
}
