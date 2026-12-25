export const title = "Encrypted Cache Lifecycle and Safe Removal";

export const colors = {
  idle: "blue",
  opening: "tan",
  open: "teal",
  reconciling: "purple",
  removing: "orange",
  aborted: "pink",
};

function gateKind(v) {
  for (const [actor, lock] of Object.entries(v.lifeFlock)) {
    if (lock !== "EX") continue;
    if (v.pc[actor].startsWith("open_")) return "open";
    return "remove";
  }
  return null;
}

export function group(v) {
  if (v.regSealed) return "aborted";
  const gate = gateKind(v);
  if (gate === "open") return "reconciling";
  if (gate === "remove") return "removing";
  if (Object.values(v.handleOpen).some(Boolean)) return "open";
  if (v.dbFile === "none" && !v.walFile && !v.shmFile) return "idle";
  return "opening";
}

export function state(v) {
  const handles = Object.values(v.handleOpen).filter(Boolean).length;
  if (v.regSealed) {
    return handles > 0
      ? "Account sealed (lifecycle lock retained, handle open)"
      : "Account sealed (lifecycle lock retained)";
  }
  const dbLabel =
    v.dbFile === "none"
      ? v.secretKey === "none"
        ? "Clean slate"
        : "Files removed, key retained"
      : `Encrypted DB (${v.dbFile}, schema ${v.liveSchema})`;

  const gate = gateKind(v);
  const leases = Object.values(v.acctFlock).filter((lock) => lock === "SH").length;
  const lockLabel = gate === "open"
    ? "Open maintenance gate held"
    : gate === "remove"
      ? "Removal gate held"
      : leases > 0
        ? `${leases} shared lease(s), ${handles} open handle(s)`
        : Object.values(v.initFlock).includes("EX")
          ? "Init lock held"
          : "No open lease";

  const marker = v.hasPendingMarker ? " [pending marker]" : "";
  const backup = v.backupState === "none"
    ? ""
    : ` [backup: ${v.postMigrationWrite ? "changed after migration" : v.backupState}]`;
  return `${dbLabel} - ${lockLabel}${marker}${backup}`;
}

export function step(action, from, to) {
  if (action.includes("OpenStart")) return "begin opening cache";
  if (action.includes("OpenLockLifeShared")) return "acquire shared lifecycle lock";
  if (action.includes("OpenLockAcctShared")) return "acquire shared account lock";
  if (action.includes("OpenFailUnlockLife")) return "unlock lifecycle lock after account contention";
  if (action.includes("OpenUnlockLifeShared")) return "release shared lifecycle lock";
  if (action.includes("OpenRegisterReader")) return "register active handle in process";
  if (action.includes("OpenFailUnlockAcct")) return "unlock account lock after gate contention";
  if (action.includes("OpenAcquireInit")) return "acquire exclusive init lock";
  if (action.includes("OpenCreateDB")) return "create cache at this build’s schema";
  if (action.includes("OpenForUse")) return "open compatible cache for use";
  if (action.includes("OpenForRemoval")) return "open compatible cache to check recovery markers";
  if (action.includes("OpenFailKeyOrFiles")) return "refuse cache with missing files or a key mismatch";
  if (action.includes("OpenRefuseNewer")) return "refuse newer schema without changing files";
  if (action.includes("OpenBeginExclusive")) return "reserve exclusive cache maintenance";
  if (action.includes("OpenLockLifeExclusive")) return "acquire exclusive lifecycle lock during open";
  if (action.includes("OpenUpgradeAccount")) return "try to upgrade the account lock during open";
  if (action.includes("OpenPrepareBackup")) return "checkpoint and snapshot the current encrypted cache";
  if (action.includes("OpenMigrate")) {
    return to.backupState === "migrated"
      ? "commit migration and publish its database digest"
      : "commit migration with the rollback manifest still incomplete";
  }
  if (action.includes("OpenRollbackUnlinkSidecars")) return "verify rollback eligibility and unlink the WAL and SHM";
  if (action.includes("OpenRollbackReplace")) return "replace the database with its encrypted backup";
  if (action.includes("OpenPruneBackup")) {
    return to.backupState === "none" ? "prune unusable rollback artifacts" : "retain rollback artifacts";
  }
  if (action.includes("OpenRestoreShared")) return "restore the shared lock and release the maintenance gate";
  if (action.includes("OpenAbortExclusive")) return "release the open-time gate and lease";
  if (action.includes("OpenReleaseInitOK")) return "open completes and releases init lock";
  if (action.includes("OpenReleaseInitFail")) return "open fails and releases init lock";
  if (action.includes("OpenReleaseLease")) return "release shared lease after open error";
  if (action.includes("CloseHandle")) return "close cache handle and release shared lease";
  if (action.includes("RemBegin")) return "start cache removal from open handle";
  if (action.includes("RemLockLifeEx")) return "acquire exclusive lifecycle lock";
  if (action.includes("RemUpgradeAcctEx")) return "upgrade account lock to exclusive";
  if (action.includes("RemRollbackRestoreFail")) {
    return to.regSealed ? "shared lock restore fails and the account is sealed" : "abort removal";
  }
  if (action.includes("RemRollbackRestoreOK")) return "abort removal cleanly and restore shared lock";
  if (action.includes("RemVerifyRemovable")) return "check DB identity and pending recovery markers";
  if (action.includes("RemCloseDB")) return "close DB handle before unlinking files";
  if (action.includes("RemUnlinkBackup")) {
    return to.backupState === "none" ? "unlink rollback manifest and backup" : "rollback file removal fails";
  }
  if (action.includes("RemUnlinkWAL")) {
    return to.walFile === false ? "unlink -wal sidecar" : "unlink -wal fails";
  }
  if (action.includes("RemUnlinkSHM")) {
    return to.shmFile === false ? "unlink -shm sidecar" : "unlink -shm fails";
  }
  if (action.includes("RemUnlinkDB")) {
    return to.dbFile === "none" ? "unlink main mail DB" : "unlink main mail DB fails";
  }
  if (action.includes("RemDeleteKey")) {
    return to.secretKey === "none" ? "delete cache encryption key" : "delete key fails";
  }
  if (action.includes("RemComplete")) return "complete removal and release locks";
  if (action.includes("UnopenRemStart")) return "start unopened cache removal";
  if (action.includes("UnopenRemLockLife")) return "acquire exclusive lifecycle lock for key cleanup";
  if (action.includes("UnopenRemLockAcct")) return "acquire exclusive account lock for key cleanup";
  if (action.includes("UnopenRemRecheck")) return "recheck whether DB files exist";
  if (action.includes("UnopenRemDelKey")) return "delete encryption key for absent DB";
  if (action.includes("UnopenRemComplete")) return "complete unopened key cleanup";
  if (action.includes("TogglePendingMarker")) {
    return to.hasPendingMarker ? "add pending recovery marker" : "clear pending recovery marker";
  }
  if (action.includes("PostMigrationDataWrite")) return "commit a write after migration";
  if (action.includes("ExternalReplaceDB")) return "external process replaces DB file";
  if (action.includes("SealedQuiescent")) return null;
  return action;
}
