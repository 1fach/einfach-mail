export const title = "Mail Write Safety and Recovery Markers";

export const colors = {
  blocked: "orange",
  ready: "teal",
  writing: "tan",
  pending: "pink",
  syncing: "blue",
};

const phases = (v) => Object.values(v.pc);

export function group(v) {
  if (phases(v).some((p) => p.startsWith("s_"))) return "syncing";
  if (phases(v).some((p) => p.endsWith("_dispatched") || p === "fw_marked")) return "writing";
  if (v.pendingSend !== "none" || v.pendingDraft !== "none") return "pending";
  if (!v.mailSyncReady || Object.values(v.folderMarker).some(Boolean)) return "blocked";
  return "ready";
}

export function state(v) {
  const sync = v.mailSyncReady ? "mail sync ready" : "mail sync required";
  const marked = Object.entries(v.folderMarker)
    .filter(([, on]) => on)
    .map(([folder]) => folder);
  const markers = marked.length ? `folder marker on ${marked.join(", ")}` : "no folder marker";
  const send = v.pendingSend === "none" ? "" : `, send marker (${v.pendingSend})`;
  const draft = v.pendingDraft === "none" ? "" : `, draft save marker (${v.pendingDraft})`;
  return `${sync}, ${markers}${send}${draft}`;
}

const labels = {
  FolderWriteReserve: "reserve the folder for a write",
  FolderWriteCheckSyncReady: "check mail sync readiness",
  FolderWriteCheckWritable: "check the folder has no write marker",
  FolderWriteRequireMarker: "commit the folder write marker",
  FolderWriteDispatch: "send the folder write to the provider",
  FolderWriteFinish: "apply the provider answer and release the folder",
  EmptyToDeletedReserve: "reserve the folder and Deleted Items for an empty",
  EmptyToDeletedCheck: "check readiness and that both folders are writable",
  EmptyToDeletedMarkSource: "commit the folder's write marker",
  EmptyToDeletedMarkDestination: "commit the Deleted Items write marker",
  EmptyToDeletedDispatch: "move the folder's messages to Deleted Items",
  EmptyToDeletedFinish: "apply the answer and release both folders",
  HierarchyWriteReserve: "reserve the account for a folder change",
  HierarchyWriteCheck: "check readiness and the fresh folder tree",
  HierarchyWriteDispatch: "send the folder change to the provider",
  HierarchyWriteFinish: "interpret the folder change",
  HierarchyWriteSync: "start the account sync after a folder change",
  SyncReserve: "reserve the account for a sync",
  SyncMarkRequired: "mark mail sync required",
  SyncFolderTree: "commit the provider's folder tree",
  SyncFolderRound: "complete a folder delta round and clear its marker",
  SyncMarkReady: "mark mail sync ready",
  SyncFail: "sync fails",
  SendReserve: "reserve the account for a send",
  SendLoadPending: "check for an unresolved send",
  SendStage: "commit the send marker",
  SendDispatch: "send the request to the provider",
  SendFinishSingle: "interpret the send",
  SendFinishCreate: "record the created reply draft",
  SendPrepareDraft: "set the reply-all recipients",
  SendAdvanceToSending: "advance the marker to the send phase",
  SendDraftDispatch: "send the saved draft",
  SendDraftFinish: "interpret the draft send",
  ResolveReserve: "user resolves the pending send",
  ResolveClear: "clear the pending send marker",
  DraftReserve: "reserve the account to save a new draft",
  DraftCheckPending: "check for an unresolved draft save",
  DraftAdopt: "continue a stopped save of the same draft",
  DraftStage: "commit the draft save marker",
  DraftDispatch: "write the draft and its files",
  DraftFinish: "interpret the draft save",
  RecoverDraftReserve: "user checks or accepts the draft",
  RecoverDraftResolve: "read the draft, or release the marker",
  Restart: "the app crashes and restarts",
};

export function step(action) {
  const name = action.split("(")[0].trim();
  return labels[name] ?? action;
}
