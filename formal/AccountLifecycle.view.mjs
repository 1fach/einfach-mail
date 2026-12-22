export const title = "Account Lifecycle and Autodiscover Origin Safety";

export const colors = {
  signedOut: "blue",
  connecting: "tan",
  active: "teal",
  discovering: "orange",
};

const phases = (v) => Object.values(v.upc);

export function group(v) {
  if (phases(v).includes("d_running")) return "discovering";
  if (phases(v).some((p) => p.startsWith("c_"))) return "connecting";
  if (v.active !== "none") return "active";
  return "signedOut";
}

export function state(v) {
  if (phases(v).includes("d_running")) {
    const approved = Object.entries(v.decisions)
      .filter(([, d]) => d === "yes")
      .map(([host]) => host);
    const creds = v.credsSent.length ? `credentials sent to ${v.credsSent.join(", ")}` : "no credentials sent";
    const trust = approved.length ? `approved ${approved.join(", ")}` : "no extra origin approved";
    return `Autodiscover running: ${trust}; ${creds}`;
  }
  const account = v.active === "none" ? "No active account" : `Active account ${v.active}`;
  return v.busy ? `${account} (operation running)` : account;
}

const labels = {
  ConnectBegin: "start connecting an account",
  ConnectVerify: "provider verifies the sign-in",
  ConnectBeginCommit: "begin the credential commit (refused after a cancel)",
  ConnectCommitSecrets: "save the credential and open the session",
  ConnectSetActive: "make the account active",
  Cancel: "user cancels the sign-in",
  RestoreBegin: "start restoring the saved account",
  RestoreFinish: "restore the saved account",
  SignOutBegin: "start signing out",
  SignOutProvider: "remove the saved credential",
  SignOutClear: "clear the active account",
  DiscoverBegin: "start Autodiscover",
  DiscoverEnd: "Autodiscover returns",
  ChainLoop: "check the redirect limit and cycle",
  Approve: "check the origin is trusted or approved",
  ConfirmAnswer: "user answers the origin prompt",
  Post: "POST the Autodiscover request (anonymous first)",
  PostAuthenticated: "resend with credentials after HTTP 401",
  CandidateNetworkError: "the candidate request fails",
};

export function step(action) {
  const name = action.split("(")[0].trim();
  return labels[name] ?? action;
}
