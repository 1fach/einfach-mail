export const title = "Calendar Write Safety and Recovery Markers";

export const colors = {
  unsynced: "blue",
  ready: "teal",
  marked: "orange",
  writing: "tan",
  pending: "pink",
};

const phases = (v) => Object.values(v.pc);

export function group(v) {
  if (phases(v).some((p) => p === "w_dispatched" || p === "c_dispatched")) return "writing";
  if (v.pendingCreation !== "none") return "pending";
  const marked = Object.values(v.writeSyncRequired).some(Boolean) ||
    Object.values(v.replacementActive).some(Boolean);
  if (marked) return "marked";
  if (Object.values(v.syncedInProc).some(Boolean)) return "ready";
  return "unsynced";
}

const listViews = (flags) =>
  Object.entries(flags)
    .filter(([, on]) => on)
    .map(([view]) => view)
    .join(", ");

export function state(v) {
  const synced = listViews(v.syncedInProc) || "none";
  const required = listViews(v.writeSyncRequired);
  const replacing = listViews(v.replacementActive);
  const parts = [`synced in this process: ${synced}`];
  if (required) parts.push(`write sync required on ${required}`);
  if (replacing) parts.push(`replacement scan on ${replacing}`);
  if (v.pendingCreation !== "none") {
    parts.push(v.pendingRejected ? "rejected creation marker" : "unresolved creation marker");
  }
  return parts.join("; ");
}

const labels = {
  SyncViewReserve: "reserve a view and start its sync",
  SyncWriteRequiredReserve: "start syncing the views marked after a write",
  SyncBegin: "load the sync strategy (a rebuild starts a replacement scan)",
  SyncProviderReset: "provider resets the cursor; a replacement scan starts",
  SyncFail: "the view sync fails",
  SyncComplete: "commit the final page and clear the view's markers",
  SyncMarkSynchronized: "allow writes from this view in this process",
  SwrListDirty: "list the other views still marked",
  SwrNext: "sync the next marked view",
  WriteReserve: "reserve the account for an event write",
  WriteCheckReady: "check every view is clean and this view synced",
  WriteMark: "mark every synchronized view for a sync",
  WriteDispatch: "send the event write to the provider",
  WriteFinish: "apply the provider answer and release the account",
  CreateReserve: "reserve the account for an event creation",
  CreateCheckReady: "check every view is clean and this view synced",
  CreateStage: "stage the creation marker or find the matching one",
  CreateDispatch: "create the event, or recover it by its creation ID",
  CreateDispatchNotCreated: "the creation request fails without creating",
  CreateFinish: "commit the confirmed event or keep the marker",
  CreateClearRejected: "mark the creation rejected and discard it",
  DiscardReserve: "user discards a rejected creation",
  DiscardMarkRejected: "mark the creation rejected",
  DiscardRemove: "remove the rejected creation marker",
  Restart: "the app crashes and restarts",
};

export function step(action) {
  const name = action.split("(")[0].trim();
  return labels[name] ?? action;
}
