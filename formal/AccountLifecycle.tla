---- MODULE AccountLifecycle ----
\* Single active account, sign-in cancellation, and challenge-first EWS
\* Autodiscover with explicit origin confirmation. Each action names the Go
\* symbol it models:
\*   - internal/application/account/workflow.go     (AccountWorkflow begin/end/setActive,
\*       ConnectAccount, RestoreAccount, SignOut, DiscoverExchangeEwsEndpoint)
\*   - internal/application/account/cancellation.go (OperationCancellation phases)
\*   - internal/application/account/session.go      (AccountSessionFactory, AccountSession; `sessions` is the
\*       provider's live session, p.active in providers/ews/provider/account.go)
\*   - internal/providers/ews/provider/account.go   (Provider.ConnectAccount calls
\*       BeginCredentialCommit before commitAccountSecrets; challengeFirstPoster.Do)
\*   - internal/providers/ews/autodiscover/discover.go (Discover, race, chain, approve, post)
\*   - internal/providers/ews/autodiscover/redirect.go (maxRedirects, redirectTarget)
\*   - internal/providers/ews/autodiscover/seed.go     (originKey trust keys)
\*   - internal/application/account/discovery_seed.go  (NormalizeExchangeEwsDiscoverySeed, the single
\*       seed normalizer behind seed.go, and ExchangeEwsOriginKey, the exact-origin key the form uses
\*       to gate a discovered <EwsUrl>; they add no transition, see `Trusted`)

EXTENDS Naturals, FiniteSets, TLC

CONSTANTS
    Users,          \* UI goroutines calling the account workflow, e.g. {u1, u2}
    Accounts,       \* accounts a user may connect, e.g. {a1, a2}
    DomainHost,     \* autodiscover.<domain> / <domain>: trusted without a prompt
    OtherHost,      \* a redirect, RedirectUrl, or SRV target outside the domain
    Emails,         \* the mailbox address and one <RedirectAddr> target
    MaxRedirects    \* redirect.go maxRedirects (5)

None == "none"
Hosts == {DomainHost, OtherHost}
\* discoverer.trusted: the mailbox domain's own origins (no seed in this model).
Trusted == {DomainHost}
\* Race turns: 0 = chain(https://autodiscover.<domain>, hops 0); 1 = the
\* unauthenticated plain-HTTP redirectProbe whose Location lands outside the
\* domain and continues as chain(target, hops 1). The SRV candidate runs the
\* same chain from hops 0, which this turn covers with one hop less.
Turns == {0, 1}
StartHost(t) == IF t = 0 THEN DomainHost ELSE OtherHost
StartHops(t) == IF t = 0 THEN 0 ELSE 1
FirstEmail == CHOOSE e \in Emails : TRUE

PermutationsUsers == Permutations(Users)

VARIABLES
    \* AccountWorkflow (workflow.go).
    busy,           \* BOOLEAN
    active,         \* Accounts \cup {None}
    upc,            \* [Users -> phase]
    opAcct,         \* [Users -> Accounts \cup {None}]
    \* OperationCancellation per connection attempt (cancellation.go).
    cancelPhase,    \* [Users -> {"none", "active", "cancelled", "commitStarted"}]
    \* Provider state.
    savedAccount,   \* Accounts \cup {None}: the saved credential
    \* Ghosts for the account part.
    sessions,       \* SUBSET Accounts with committed credentials and a live provider session
    everCancelled,  \* [Users -> BOOLEAN]
    committed,      \* [Users -> BOOLEAN] commitAccountSecrets ran for this attempt

    \* Autodiscover (discover.go) for the discovery the busy user runs.
    hasCreds,       \* BOOLEAN challenge-gated credentials were provided
    cpc,            \* [Turns -> candidate phase]
    target,         \* [Turns -> Hosts]
    email,          \* [Turns -> Emails]
    hops,           \* [Turns -> 0..MaxRedirects+1]
    visited,        \* [Turns -> SUBSET (Hosts \X Emails)]
    decisions,      \* [Hosts -> {"unasked", "yes", "no"}] discoverer.decisions
    authClient,     \* [Hosts -> BOOLEAN] challengeFirstPoster.authClient per origin
    \* Ghosts for the discovery part.
    challenged,     \* SUBSET Hosts that answered an anonymous POST with HTTP 401
    credsSent,      \* SUBSET Hosts that received credentials
    requested,      \* SUBSET Hosts that received any POST
    postCount       \* [Turns -> 0..MaxRedirects+2] POSTs sent by this chain

vars == <<busy, active, upc, opAcct, cancelPhase, savedAccount, sessions, everCancelled, committed,
          hasCreds, cpc, target, email, hops, visited, decisions, authClient,
          challenged, credsSent, requested, postCount>>

accountVars == <<busy, active, upc, opAcct, cancelPhase, savedAccount, sessions, everCancelled, committed>>
discoveryVars == <<hasCreds, cpc, target, email, hops, visited, decisions, authClient,
                   challenged, credsSent, requested, postCount>>

UserPhases == {"idle",
               "c_verify", "c_verified", "c_committing", "c_set_active",
               "r_restore", "o_signout", "o_clear",
               "d_running"}
CandidatePhases == {"off", "loop", "approve", "confirm", "post", "auth", "done_ok", "done_err"}

TypeOK ==
    /\ busy \in BOOLEAN
    /\ active \in Accounts \cup {None}
    /\ upc \in [Users -> UserPhases]
    /\ opAcct \in [Users -> Accounts \cup {None}]
    /\ cancelPhase \in [Users -> {"none", "active", "cancelled", "commitStarted"}]
    /\ savedAccount \in Accounts \cup {None}
    /\ sessions \in SUBSET Accounts
    /\ everCancelled \in [Users -> BOOLEAN]
    /\ committed \in [Users -> BOOLEAN]
    /\ hasCreds \in BOOLEAN
    /\ cpc \in [Turns -> CandidatePhases]
    /\ target \in [Turns -> Hosts]
    /\ email \in [Turns -> Emails]
    /\ hops \in [Turns -> 0..(MaxRedirects + 1)]
    /\ visited \in [Turns -> SUBSET (Hosts \X Emails)]
    /\ decisions \in [Hosts -> {"unasked", "yes", "no"}]
    /\ authClient \in [Hosts -> BOOLEAN]
    /\ challenged \in SUBSET Hosts
    /\ credsSent \in SUBSET Hosts
    /\ requested \in SUBSET Hosts
    /\ postCount \in [Turns -> 0..(MaxRedirects + 2)]

DiscoveryIdle ==
    /\ hasCreds = FALSE
    /\ cpc = [t \in Turns |-> "off"]
    /\ target = [t \in Turns |-> StartHost(t)]
    /\ email = [t \in Turns |-> FirstEmail]
    /\ hops = [t \in Turns |-> StartHops(t)]
    /\ visited = [t \in Turns |-> {}]
    /\ decisions = [h \in Hosts |-> "unasked"]
    /\ authClient = [h \in Hosts |-> FALSE]
    /\ challenged = {}
    /\ credsSent = {}
    /\ requested = {}
    /\ postCount = [t \in Turns |-> 0]

Init ==
    /\ busy = FALSE
    /\ active = None
    /\ upc = [u \in Users |-> "idle"]
    /\ opAcct = [u \in Users |-> None]
    /\ cancelPhase = [u \in Users |-> "none"]
    /\ savedAccount = None
    /\ sessions = {}
    /\ everCancelled = [u \in Users |-> FALSE]
    /\ committed = [u \in Users |-> FALSE]
    /\ DiscoveryIdle

-----------------------------------------------------------------------------
\* AccountWorkflow.begin / end.

\* begin(connecting): one operation at a time; a connection or discovery also
\* needs no active account.
Begin(connecting) ==
    /\ ~busy
    /\ connecting => active = None
    /\ busy' = TRUE

\* end() and back to idle with cleared locals.
EndOp(u) ==
    /\ busy' = FALSE
    /\ upc' = [upc EXCEPT ![u] = "idle"]
    /\ opAcct' = [opAcct EXCEPT ![u] = None]

-----------------------------------------------------------------------------
\* ConnectAccount with OperationCancellation (workflow.go, cancellation.go,
\* provider/account.go Provider.ConnectAccount).

ConnectBegin(u, a) ==
    /\ upc[u] = "idle"
    /\ Begin(TRUE)
    /\ upc' = [upc EXCEPT ![u] = "c_verify"]
    /\ opAcct' = [opAcct EXCEPT ![u] = a]
    /\ cancelPhase' = [cancelPhase EXCEPT ![u] = "active"]   \* NewOperationCancellation
    /\ everCancelled' = [everCancelled EXCEPT ![u] = FALSE]
    /\ committed' = [committed EXCEPT ![u] = FALSE]
    /\ UNCHANGED <<active, savedAccount, sessions, discoveryVars>>

\* openVerifiedSession: the provider verifies the credentials; it fails on a
\* network or auth error, or when Done() closed because of a cancellation.
ConnectVerify(u) ==
    /\ upc[u] = "c_verify"
    /\ \/ /\ upc' = [upc EXCEPT ![u] = "c_verified"]
          /\ UNCHANGED <<busy, opAcct>>
       \/ EndOp(u)
    /\ UNCHANGED <<active, cancelPhase, savedAccount, sessions, everCancelled, committed, discoveryVars>>

\* OperationCancellation.BeginCredentialCommit: ErrSignInCancelled after a
\* cancellation, otherwise the commit phase starts.
ConnectBeginCommit(u) ==
    /\ upc[u] = "c_verified"
    /\ IF cancelPhase[u] = "cancelled"
       THEN /\ EndOp(u)
            /\ UNCHANGED cancelPhase
       ELSE /\ cancelPhase' = [cancelPhase EXCEPT ![u] = "commitStarted"]
            /\ upc' = [upc EXCEPT ![u] = "c_committing"]
            /\ UNCHANGED <<busy, opAcct>>
    /\ UNCHANGED <<active, savedAccount, sessions, everCancelled, committed, discoveryVars>>

\* commitAccountSecrets saves the credential and settings; the provider session
\* becomes the active one. A failure closes the session.
ConnectCommitSecrets(u) ==
    /\ upc[u] = "c_committing"
    /\ \/ /\ committed' = [committed EXCEPT ![u] = TRUE]
          /\ savedAccount' = opAcct[u]
          /\ sessions' = sessions \cup {opAcct[u]}
          /\ upc' = [upc EXCEPT ![u] = "c_set_active"]
          /\ UNCHANGED <<busy, opAcct>>
       \/ /\ EndOp(u)
          /\ UNCHANGED <<committed, savedAccount, sessions>>
    /\ UNCHANGED <<active, cancelPhase, everCancelled, discoveryVars>>

\* setActive(true, profile), then the deferred end().
ConnectSetActive(u) ==
    /\ upc[u] = "c_set_active"
    /\ active' = opAcct[u]
    /\ EndOp(u)
    /\ UNCHANGED <<cancelPhase, savedAccount, sessions, everCancelled, committed, discoveryVars>>

\* OperationCancellation.Cancel: only while still active.
Cancel(u) ==
    /\ upc[u] \in {"c_verify", "c_verified", "c_committing", "c_set_active"}
    /\ IF cancelPhase[u] = "active"
       THEN /\ cancelPhase' = [cancelPhase EXCEPT ![u] = "cancelled"]
            /\ everCancelled' = [everCancelled EXCEPT ![u] = TRUE]
       ELSE UNCHANGED <<cancelPhase, everCancelled>>
    /\ UNCHANGED <<busy, active, upc, opAcct, savedAccount, sessions, committed, discoveryVars>>

-----------------------------------------------------------------------------
\* RestoreAccount and SignOut.

RestoreBegin(u) ==
    /\ upc[u] = "idle"
    /\ Begin(FALSE)
    /\ upc' = [upc EXCEPT ![u] = "r_restore"]
    /\ UNCHANGED <<active, opAcct, cancelPhase, savedAccount, sessions, everCancelled, committed,
                   discoveryVars>>

\* provider.RestoreAccount reopens the saved account; setActive(found, ...).
RestoreFinish(u) ==
    /\ upc[u] = "r_restore"
    /\ \/ /\ savedAccount /= None
          /\ sessions' = {savedAccount}
          /\ active' = savedAccount
       \/ /\ savedAccount = None
          /\ active' = None
          /\ UNCHANGED sessions
       \/ UNCHANGED <<sessions, active>>   \* restore error
    /\ EndOp(u)
    /\ UNCHANGED <<cancelPhase, savedAccount, everCancelled, committed, discoveryVars>>

SignOutBegin(u) ==
    /\ upc[u] = "idle"
    /\ Begin(FALSE)
    /\ upc' = [upc EXCEPT ![u] = "o_signout"]
    /\ UNCHANGED <<active, opAcct, cancelPhase, savedAccount, sessions, everCancelled, committed,
                   discoveryVars>>

\* provider.SignOut removes the saved credential and closes the session.
SignOutProvider(u) ==
    /\ upc[u] = "o_signout"
    /\ \/ /\ savedAccount' = None
          /\ sessions' = {}
          /\ upc' = [upc EXCEPT ![u] = "o_clear"]
          /\ UNCHANGED <<busy, opAcct>>
       \/ /\ EndOp(u)
          /\ UNCHANGED <<savedAccount, sessions>>
    /\ UNCHANGED <<active, cancelPhase, everCancelled, committed, discoveryVars>>

\* setActive(false), then end().
SignOutClear(u) ==
    /\ upc[u] = "o_clear"
    /\ active' = None
    /\ EndOp(u)
    /\ UNCHANGED <<cancelPhase, savedAccount, sessions, everCancelled, committed, discoveryVars>>

-----------------------------------------------------------------------------
\* DiscoverExchangeEwsEndpoint -> autodiscover.Discover (discover.go).

\* begin(true), then Discover starts every candidate of the race at once.
\* Simplification: the model keeps AccountWorkflow.busy held for the whole
\* discovery. In Go, DiscoverExchangeEwsEndpoint(Start) releases busy when it
\* returns DiscoveryConfirmationRequired from awaitDiscoveryStep
\* (provider/account.go), and the paused discovery waits for the user in the
\* background. One discovery at a time comes from Provider.p.discovery with
\* setPendingDiscovery and clearPendingDiscovery, which stop the old run before
\* a new one starts. Holding busy is safe here because Connect, Restore, and
\* SignOut touch sessions and a discovery does not.
DiscoverBegin(u) ==
    /\ upc[u] = "idle"
    /\ Begin(TRUE)
    /\ upc' = [upc EXCEPT ![u] = "d_running"]
    /\ \E creds \in BOOLEAN : hasCreds' = creds
    /\ cpc' = [t \in Turns |-> "loop"]
    /\ UNCHANGED <<active, opAcct, cancelPhase, savedAccount, sessions, everCancelled, committed,
                   target, email, hops, visited, decisions, authClient, challenged, credsSent,
                   requested, postCount>>

CandidateFail(t) ==
    /\ cpc' = [cpc EXCEPT ![t] = "done_err"]

\* chain loop head: the hop limit, then the (target, email) cycle check.
ChainLoop(t) ==
    /\ cpc[t] = "loop"
    /\ LET key == <<target[t], email[t]>> IN
       CASE hops[t] > MaxRedirects -> CandidateFail(t) /\ UNCHANGED visited  \* ErrTooManyRedirects
         [] key \in visited[t] -> CandidateFail(t) /\ UNCHANGED visited      \* ErrRedirectCycle
         [] OTHER ->
              /\ visited' = [visited EXCEPT ![t] = @ \cup {key}]
              /\ cpc' = [cpc EXCEPT ![t] = "approve"]
    /\ UNCHANGED <<accountVars, hasCreds, target, email, hops, decisions, authClient,
                   challenged, credsSent, requested, postCount>>

\* approve: a trusted origin passes. Any other origin waits for every earlier
\* turn; an earlier success is errSuperseded. Then the user is asked once per
\* host (Confirm, serialized by confirmMu), and a refusal is ErrOriginDeclined.
Approve(t) ==
    /\ cpc[t] = "approve"
    /\ LET h == target[t]
           earlier == {s \in Turns : s < t}
       IN
       CASE h \in Trusted ->
              cpc' = [cpc EXCEPT ![t] = "post"]
         [] \E s \in earlier : cpc[s] = "done_ok" ->
              CandidateFail(t)
         [] \A s \in earlier : cpc[s] = "done_err" ->
              CASE decisions[h] = "yes" -> cpc' = [cpc EXCEPT ![t] = "post"]
                [] decisions[h] = "no" -> CandidateFail(t)
                [] OTHER ->
                     /\ \A s \in Turns : cpc[s] /= "confirm"   \* confirmMu
                     /\ cpc' = [cpc EXCEPT ![t] = "confirm"]
         [] OTHER -> FALSE   \* still waiting on <-d.done[earlier]
    /\ UNCHANGED <<accountVars, hasCreds, target, email, hops, visited, decisions, authClient,
                   challenged, credsSent, requested, postCount>>

\* Config.Confirm: the user answers the prompt for this origin.
ConfirmAnswer(t) ==
    /\ cpc[t] = "confirm"
    /\ \E yes \in BOOLEAN :
          /\ decisions' = [decisions EXCEPT ![target[t]] = IF yes THEN "yes" ELSE "no"]
          /\ cpc' = [cpc EXCEPT ![t] = IF yes THEN "post" ELSE "done_err"]
    /\ UNCHANGED <<accountVars, hasCreds, target, email, hops, visited, authClient,
                   challenged, credsSent, requested, postCount>>

\* What a POX POST can answer after the request reached the origin.
\* "redirect" covers an HTTP 3xx Location and a POX RedirectUrl, both checked
\* by redirectTarget; "addr" is a POX RedirectAddr.
HandleAnswer(t, answer, nextHost) ==
    CASE answer = "settings" ->
           /\ cpc' = [cpc EXCEPT ![t] = "done_ok"]
           /\ UNCHANGED <<target, email, hops>>
      [] answer = "redirect" ->
           /\ cpc' = [cpc EXCEPT ![t] = "loop"]
           /\ target' = [target EXCEPT ![t] = nextHost]
           /\ hops' = [hops EXCEPT ![t] = @ + 1]
           /\ UNCHANGED email
      [] answer = "addr" ->
           /\ cpc' = [cpc EXCEPT ![t] = "loop"]
           /\ \E e \in Emails : email' = [email EXCEPT ![t] = e]
           /\ hops' = [hops EXCEPT ![t] = @ + 1]
           /\ UNCHANGED target
      [] OTHER ->   \* HTTP error, POX error, final 401, invalid redirect target
           /\ cpc' = [cpc EXCEPT ![t] = "done_err"]
           /\ UNCHANGED <<target, email, hops>>

\* RedirectAddr is explored on the redirect-probe turn, which also carries the
\* hop limit and cycle checks of the same chain code.
Answers(t) == IF t = 0 THEN {"settings", "redirect", "error"}
              ELSE {"settings", "redirect", "addr", "error"}

\* post -> poster(origin).Do = challengeFirstPoster.Do: an origin that already
\* answered 401 with credentials provided reuses its authenticated client;
\* otherwise the request goes anonymously first.
Post(t) ==
    /\ cpc[t] = "post"
    /\ LET h == target[t] IN
       /\ requested' = requested \cup {h}
       /\ postCount' = [postCount EXCEPT ![t] = @ + 1]
       /\ IF authClient[h]
          THEN /\ credsSent' = credsSent \cup {h}
               /\ \E answer \in Answers(t), next \in Hosts : HandleAnswer(t, answer, next)
               /\ UNCHANGED <<challenged, authClient>>
          ELSE \/ /\ \E answer \in Answers(t), next \in Hosts : HandleAnswer(t, answer, next)
                  /\ UNCHANGED <<challenged, authClient, credsSent>>
               \/ \* HTTP 401: with credentials, build the auth client from the
                  \* challenge; without them the chain ends with ErrAuthRequired.
                  /\ challenged' = challenged \cup {h}
                  /\ IF hasCreds
                     THEN /\ authClient' = [authClient EXCEPT ![h] = TRUE]
                          /\ cpc' = [cpc EXCEPT ![t] = "auth"]
                     ELSE /\ cpc' = [cpc EXCEPT ![t] = "done_err"]
                          /\ UNCHANGED authClient
                  /\ UNCHANGED <<credsSent, target, email, hops>>
    /\ UNCHANGED <<accountVars, hasCreds, visited, decisions>>

\* challengeFirstPoster.Do resends the request on the authenticated client.
PostAuthenticated(t) ==
    /\ cpc[t] = "auth"
    /\ credsSent' = credsSent \cup {target[t]}
    /\ \E answer \in Answers(t), next \in Hosts : HandleAnswer(t, answer, next)
    /\ UNCHANGED <<accountVars, hasCreds, visited, decisions, authClient, challenged,
                   requested, postCount>>

\* A request in flight fails: network error, or the race's cancel() after an
\* earlier turn won.
CandidateNetworkError(t) ==
    /\ cpc[t] \in {"post", "auth"}
    /\ CandidateFail(t)
    /\ UNCHANGED <<accountVars, hasCreds, target, email, hops, visited, decisions, authClient,
                   challenged, credsSent, requested, postCount>>

\* race returns once every candidate settled; closePosters; end().
DiscoverEnd(u) ==
    /\ upc[u] = "d_running"
    /\ \A t \in Turns : cpc[t] \in {"done_ok", "done_err"}
    /\ EndOp(u)
    \* The next Discover builds a fresh discoverer (decisions, posters).
    /\ hasCreds' = FALSE
    /\ cpc' = [t \in Turns |-> "off"]
    /\ target' = [t \in Turns |-> StartHost(t)]
    /\ email' = [t \in Turns |-> FirstEmail]
    /\ hops' = [t \in Turns |-> StartHops(t)]
    /\ visited' = [t \in Turns |-> {}]
    /\ decisions' = [h \in Hosts |-> "unasked"]
    /\ authClient' = [h \in Hosts |-> FALSE]
    /\ challenged' = {}
    /\ credsSent' = {}
    /\ requested' = {}
    /\ postCount' = [t \in Turns |-> 0]
    /\ UNCHANGED <<active, cancelPhase, savedAccount, sessions, everCancelled, committed>>

-----------------------------------------------------------------------------

Next ==
    \/ \E u \in Users :
        \/ \E a \in Accounts : ConnectBegin(u, a)
        \/ ConnectVerify(u)
        \/ ConnectBeginCommit(u)
        \/ ConnectCommitSecrets(u)
        \/ ConnectSetActive(u)
        \/ Cancel(u)
        \/ RestoreBegin(u)
        \/ RestoreFinish(u)
        \/ SignOutBegin(u)
        \/ SignOutProvider(u)
        \/ SignOutClear(u)
        \/ DiscoverBegin(u)
        \/ DiscoverEnd(u)
    \/ \E t \in Turns :
        \/ ChainLoop(t)
        \/ Approve(t)
        \/ ConfirmAnswer(t)
        \/ Post(t)
        \/ PostAuthenticated(t)
        \/ CandidateNetworkError(t)

Spec == Init /\ [][Next]_vars

-----------------------------------------------------------------------------
\* Safety properties.

\* A cancelled sign-in never starts or reaches the credential commit.
CommitNeverAfterCancel ==
    \A u \in Users : everCancelled[u] => cancelPhase[u] /= "commitStarted" /\ ~committed[u]

\* At most one account holds a live session, and between operations the
\* active account is that one.
AtMostOneActiveSession ==
    /\ Cardinality(sessions) <= 1
    /\ (~busy /\ active /= None) => active \in sessions

\* No Autodiscover request reaches an origin outside the mailbox domain unless
\* the user approved that origin.
NoRequestToUnapprovedOrigin ==
    requested \subseteq Trusted \cup {h \in Hosts : decisions[h] = "yes"}

\* Credentials reach only approved origins, only after that origin answered
\* HTTP 401, and only when the user provided them.
NoCredentialsWithoutApprovalAndChallenge ==
    /\ credsSent \subseteq Trusted \cup {h \in Hosts : decisions[h] = "yes"}
    /\ credsSent \subseteq challenged
    /\ ~hasCreds => credsSent = {}

\* A prompt for a later candidate appears only after every earlier candidate failed.
NoPromptBeforeEarlierCandidatesFailed ==
    \A t \in Turns : cpc[t] = "confirm" => \A s \in Turns : s < t => cpc[s] = "done_err"

\* No chain posts after more than MaxRedirects redirects, and none posts the same
\* (target, mailbox) twice.
RedirectChainBounded ==
    \A t \in Turns :
        /\ cpc[t] \in {"post", "auth"} => hops[t] <= MaxRedirects
        /\ postCount[t] <= Cardinality(visited[t])

====
