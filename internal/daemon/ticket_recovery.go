package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cloudvane/litefactory/internal/github"
	"github.com/cloudvane/litefactory/internal/naming"
	"github.com/cloudvane/litefactory/internal/projectconnection"
	"github.com/cloudvane/litefactory/internal/store"
	"github.com/cloudvane/litefactory/internal/ticket"
)

const recoveryPageSize = 50
const reconciliationInterval = 24 * time.Hour

// A retained session may precede discovery for its exact connection version.
// Initialize only that version; its snapshot supplies the verified container,
// while the store preserves enrollment continuity without borrowing cursors.
func (d *Daemon) snapshotTicketRecovery(ctx context.Context, snapshot store.ExecutionSnapshot) (store.TicketRecoveryPosition, error) {
	position, err := d.db.GetTicketRecoveryPosition(ctx, snapshot.TicketVersionID)
	if errors.Is(err, store.ErrNotFound) {
		version, loadErr := d.db.GetConnectionVersion(ctx, snapshot.TicketVersionID)
		if loadErr != nil {
			return store.TicketRecoveryPosition{}, loadErr
		}
		enrollment := version.CreatedAt
		if version.Provenance == "legacy" {
			repo, loadErr := d.db.GetRepo(ctx, version.RepoID)
			if loadErr != nil {
				return store.TicketRecoveryPosition{}, loadErr
			}
			enrollment = repo.CreatedAt
		}
		position, err = d.db.InitTicketRecoveryPosition(ctx, version, enrollment)
	}
	if err != nil {
		return store.TicketRecoveryPosition{}, err
	}
	// Repeat pinning after interrupted initialization, too. A conflict must
	// never become successful merely because the row now exists.
	return d.db.PinTicketRecoveryContainer(ctx, snapshot.TicketVersionID, position.Revision, snapshot.TicketRemoteID)
}

type ticketRecoveryDiscovery interface {
	ChangesPage(context.Context, string, time.Time, ticket.DiscoveryCursor, int) (ticket.ChangePage, error)
	ReplyChangesPage(context.Context, string, time.Time, ticket.DiscoveryCursor, int) (ticket.ChangePage, error)
	ReconcilePage(context.Context, string, ticket.DiscoveryCursor, int) (ticket.ChangePage, error)
}

func recoveryCursor(raw string) (ticket.DiscoveryCursor, error) {
	if raw == "" {
		return ticket.DiscoveryCursor{}, nil
	}
	var cursor ticket.DiscoveryCursor
	err := json.Unmarshal([]byte(raw), &cursor)
	return cursor, err
}
func encodedRecoveryCursor(cursor ticket.DiscoveryCursor) (string, error) {
	if cursor == (ticket.DiscoveryCursor{}) {
		return "", nil
	}
	raw, err := json.Marshal(cursor)
	return string(raw), err
}

// recoverSource performs at most one page of each stream per scheduling pass.
// The page's signals and continuation commit together; a finished ticket stream
// never moves coverage while the reply stream is unfinished.
func (d *Daemon) recoverSource(ctx context.Context, q *repoQueue, now time.Time) (bool, error) {
	version, err := d.db.CurrentConnection(ctx, q.repo.ID, store.TicketConnection)
	if err != nil {
		return false, err
	}
	ctx = quotaVersionContext(ctx, version)
	ctx = context.WithValue(ctx, recoveryTickKey{}, now)
	ctx, finish, err := d.linearFallback(ctx, version, false)
	if err != nil {
		return false, err
	}
	defer finish()
	clients, err := d.connections.Clients(ctx, version, 0)
	if err != nil {
		return false, err
	}
	// A settled scope observation spends no discovery budget step.
	container, hit, err := cachedContainerIdentity(ctx, version.ID, 0)
	if !hit {
		container, err = discoveryCall(ctx, d, discoveryKey(q.forgeRepo, "recovery-container", 0), 1, func(ctx context.Context) (ticket.Identity, error) {
			return tickContainerIdentity(ctx, clients.Tickets, version.ID, 0, version.Destination)
		})
	}
	if err != nil {
		return false, err
	}
	if container.Provider != version.Provider || container.Origin != version.Origin || (version.RemoteID != "" && version.RemoteID != container.RemoteID) {
		return false, store.ErrTicketIdentityConflict
	}
	enrollment := version.CreatedAt
	if version.Provenance == "legacy" {
		enrollment = q.repo.CreatedAt
	}
	position, err := d.db.InitTicketRecoveryPosition(ctx, version, enrollment)
	if err != nil {
		return false, err
	}
	position, err = d.db.PinTicketRecoveryContainer(ctx, version.ID, position.Revision, container.RemoteID)
	if err != nil {
		return false, err
	}
	adapter := ticketRecoveryDiscovery(clients.Tickets)
	if position.ScanThrough.IsZero() || (position.TicketsComplete && position.RepliesComplete) {
		position.ScanThrough = now
		position.TicketsComplete, position.RepliesComplete = false, false
		position.TicketCursor, position.ReplyCursor = "", ""
		position, err = d.db.CommitTicketRecoveryPage(ctx, position, position.Revision, nil)
		if err != nil {
			return false, err
		}
	}
	since := position.CompletedThrough.Add(-ListingOverlap)
	if since.Before(position.EnrollmentAt) {
		since = position.EnrollmentAt
	}
	listed := make(map[string]struct{})
	for _, stream := range []string{"tickets", "replies"} {
		if stream == "tickets" && position.TicketsComplete || stream == "replies" && position.RepliesComplete {
			continue
		}
		raw := position.TicketCursor
		if stream == "replies" {
			raw = position.ReplyCursor
		}
		cursor, err := recoveryCursor(raw)
		if err != nil {
			return false, d.restartRecovery(ctx, position)
		}
		page, err := discoveryCall(ctx, d, discoveryKey(q.forgeRepo, "recovery-"+stream, 0), 1, func(ctx context.Context) (ticket.ChangePage, error) {
			if stream == "tickets" {
				return adapter.ChangesPage(ctx, version.Destination, since, cursor, recoveryPageSize)
			}
			return adapter.ReplyChangesPage(ctx, version.Destination, since, cursor, recoveryPageSize)
		})
		if err != nil {
			if errors.Is(err, github.ErrInvalidArgument) || errors.Is(err, ticket.ErrInvalidCursor) {
				return false, d.restartRecovery(ctx, position)
			}
			return false, err
		}
		observations, err := d.recoveryObservations(ctx, version, position, page, now, clients.Tickets)
		if err != nil {
			return false, err
		}
		for _, snapshot := range page.Tickets {
			listed[snapshot.Ref.Locator.Key] = struct{}{}
		}
		for _, locator := range page.Locators {
			listed[locator.Key] = struct{}{}
		}
		q.listed = len(listed)
		next, err := encodedRecoveryCursor(page.Next)
		if err != nil {
			return false, err
		}
		if !page.Complete && next == "" {
			return false, fmt.Errorf("daemon: incomplete recovery page has no continuation")
		}
		if stream == "tickets" {
			position.TicketCursor, position.TicketsComplete = next, page.Complete
		} else {
			position.ReplyCursor, position.RepliesComplete = next, page.Complete
		}
		if position.TicketsComplete && position.RepliesComplete {
			position.CompletedThrough = position.ScanThrough
		}
		position, err = d.db.CommitTicketRecoveryPage(ctx, position, position.Revision, observations)
		if err != nil {
			return false, err
		}
	}
	if position.ReconcileCompletedAt.IsZero() || now.Sub(position.ReconcileCompletedAt) >= reconciliationInterval || position.ReconcileCursor != "" {
		cursor, err := recoveryCursor(position.ReconcileCursor)
		if err != nil {
			position.ReconcileCursor = ""
			_, err = d.db.CommitTicketRecoveryPage(ctx, position, position.Revision, nil)
			return false, err
		}
		page, err := discoveryCall(ctx, d, discoveryKey(q.forgeRepo, "reconciliation", 0), 1, func(ctx context.Context) (ticket.ChangePage, error) {
			return adapter.ReconcilePage(ctx, version.Destination, cursor, recoveryPageSize)
		})
		if err != nil {
			if errors.Is(err, github.ErrInvalidArgument) || errors.Is(err, ticket.ErrInvalidCursor) {
				position.ReconcileCursor = ""
				_, err = d.db.CommitTicketRecoveryPage(ctx, position, position.Revision, nil)
				return false, err
			}
			return false, err
		}
		observations, err := d.recoveryObservations(ctx, version, position, page, now, clients.Tickets)
		if err != nil {
			return false, err
		}
		position.ReconcileCursor, err = encodedRecoveryCursor(page.Next)
		if err != nil {
			return false, err
		}
		if page.Complete {
			position.ReconcileCompletedAt = now
		}
		if _, err = d.db.CommitTicketRecoveryPage(ctx, position, position.Revision, observations); err != nil {
			return false, err
		}
	}
	return position.TicketsComplete && position.RepliesComplete, nil
}

func (d *Daemon) restartRecovery(ctx context.Context, p store.TicketRecoveryPosition) error {
	p.TicketCursor, p.ReplyCursor = "", ""
	p.TicketsComplete, p.RepliesComplete = false, false
	_, err := d.db.CommitTicketRecoveryPage(ctx, p, p.Revision, nil)
	return err
}

func (d *Daemon) recoveryObservations(ctx context.Context, v store.ConnectionVersion, p store.TicketRecoveryPosition, page ticket.ChangePage, now time.Time, adapter projectconnection.TicketClient) ([]store.PendingTicketObservation, error) {
	ctx = quotaVersionContext(ctx, v)
	snapshots := append([]ticket.Snapshot(nil), page.Tickets...)
	for _, locator := range page.Locators {
		if locator.Provider != v.Provider || locator.Origin != v.Origin || locator.Container != v.Destination {
			return nil, store.ErrTicketIdentityConflict
		}
		snapshot, err := discoveryCall(ctx, d, discoveryKey(githubRepo(v.Destination), "recovery-resolve", mustTicketNumber(locator.Key)), 1, func(ctx context.Context) (ticket.Snapshot, error) { return adapter.Resolve(ctx, locator) })
		if errors.Is(err, github.ErrNotFound) || (errors.Is(err, github.ErrInvalidArgument) || errors.Is(err, ticket.ErrInvalidCursor)) {
			continue
		}
		if err != nil {
			return nil, err
		}
		snapshots = append(snapshots, snapshot)
	}
	out := make([]store.PendingTicketObservation, 0, len(snapshots))
	for _, snapshot := range snapshots {
		ref := snapshot.Ref
		if ref.Validate() != nil || ref.Identity.Provider != v.Provider || ref.Identity.Origin != v.Origin || ref.Locator.Container != v.Destination {
			return nil, store.ErrTicketIdentityConflict
		}
		// Reconciliation also visits old tickets because enrolled replies may be new.
		out = append(out, store.PendingTicketObservation{ConnectionVersionID: v.ID, RepoID: v.RepoID, Provider: v.Provider, Origin: v.Origin, Container: v.Destination, ContainerID: p.ContainerID, TicketID: ref.Identity.RemoteID, TicketKey: ref.Locator.Key, ObservedAt: now})
	}
	return out, nil
}
func githubRepo(container string) github.Repo {
	owner, name, _ := strings.Cut(container, "/")
	return github.Repo{Owner: owner, Name: name}
}
func mustTicketNumber(key string) int { n, _ := strconv.Atoi(key); return n }

// drainTicketObservationsWithinBudget runs the pending observation drain as
// best effort inside discovery. The drain rereads every row from its provider
// one at a time, so a large backlog (after a provider outage, #1528) can take
// longer than the whole discovery phase. It therefore gets only part of the
// time left on ctx: when that budget runs out the rows not yet reached stay
// pending for a later tick, discovery goes on with the rest of its deadline,
// and dispatch still runs and clears the session-bound rows already queued.
// Cancellation or expiry of ctx itself is still returned.
func (d *Daemon) drainTicketObservationsWithinBudget(ctx context.Context, byRepo map[int64]*repoQueue, seen map[int64]*candidate) error {
	drainCtx := ctx
	if deadline, ok := ctx.Deadline(); ok {
		var cancel context.CancelFunc
		drainCtx, cancel = context.WithDeadline(ctx, time.Now().Add(time.Until(deadline)/2))
		defer cancel()
	}
	err := d.drainTicketObservations(drainCtx, byRepo, seen)
	if err != nil && ctx.Err() == nil && errors.Is(drainCtx.Err(), context.DeadlineExceeded) {
		d.log.WarnContext(ctx, "pending ticket observation drain stopped at its time budget; the remaining rows stay pending", slog.Any("error", err))
		return nil
	}
	return err
}

// drainTicketObservations converts durable qualified signals into the existing
// session backlog and child discovery records. Clearing follows that handoff;
// generation checks keep observations received during the read pending.
func (d *Daemon) drainTicketObservations(ctx context.Context, byRepo map[int64]*repoQueue, seen map[int64]*candidate) error {
	if d.connections == nil {
		return nil
	}
	pending, err := d.db.ListPendingTicketObservations(ctx, 0)
	if err != nil {
		return err
	}
	verifiedContainers := make(map[int64]ticket.Identity)
	failedSources := make(map[int64]bool)
	pending = d.rotateTicketObservations(pending)
	for _, observation := range pending {
		// Out of time: leave this and every later row pending. Going on would
		// only turn each reread into a deadline error recorded against its
		// session or source.
		if err := ctx.Err(); err != nil {
			return err
		}
		if failedSources[observation.ConnectionVersionID] {
			continue
		}
		q := byRepo[observation.RepoID]
		if q == nil {
			continue
		}
		// State is unknown until the provider reread succeeds. Keep the logged
		// version and generation tied to the observation, even for saved sources.
		state, stateReason := "unavailable", "unavailable"
		warnRejection := func(reason, disposition string, err error) {
			// A replaced connection or a closed issue is routine; only the rest is worth a warning.
			level := slog.LevelWarn
			if reason == "connection_disabled_or_replaced" || reason == "closed_unadmitted" {
				level = slog.LevelDebug
			}
			q.log.Log(ctx, level, "ticket observation admission rejected",
				slog.Int64("project_id", observation.RepoID),
				slog.Int64("connection_version_id", observation.ConnectionVersionID),
				slog.String("provider", string(observation.Provider)),
				slog.String("origin", string(observation.Origin)),
				slog.String("ticket_id", observation.TicketID),
				slog.Int64("generation", observation.Generation),
				slog.String("state", state), slog.String("state_reason", stateReason),
				slog.String("reason", reason), slog.String("disposition", disposition),
				slog.Any("error", err))
		}
		version, err := d.db.GetConnectionVersion(ctx, observation.ConnectionVersionID)
		if err != nil {
			return err
		}
		// An observation from a disabled or replaced connection whose ticket has
		// no admitted session can never be admitted; the current connection
		// observes the same ticket itself. Drop it before any provider read:
		// retaining it re-read Linear on every pass (most of the cockpit
		// allowance on 2026-10-14) only to reject it again.
		if current, currentErr := d.db.CurrentConnection(ctx, observation.RepoID, store.TicketConnection); currentErr == nil && (!current.Enabled || current.ID != version.ID) {
			identity := ticket.Identity{Provider: observation.Provider, Origin: observation.Origin, RemoteID: observation.TicketID}
			if _, sessionErr := d.db.GetSessionByTicket(ctx, identity); errors.Is(sessionErr, store.ErrNotFound) {
				if !current.Enabled {
					// The source is disabled: re-enabling may admit it later.
					warnRejection("connection_disabled_or_replaced", "retained", nil)
					continue
				}
				warnRejection("connection_disabled_or_replaced", "dropped", nil)
				if err = d.db.ClearPendingTicketObservation(ctx, observation.ConnectionVersionID, observation.TicketID, observation.Generation); err != nil {
					return err
				}
				continue
			}
		}
		ctx := quotaVersionContext(ctx, version)
		ctx, finish, err := d.linearFallback(ctx, version, true)
		if err != nil {
			failedSources[version.ID] = true
			continue
		}
		transferred := false
		defer func() {
			if !transferred {
				finish()
			}
		}()
		transfer := func(c *candidate) {
			if r, ok := ctx.Value(quotaReservationKey{}).(*discoveryReservation); ok && r.fallback {
				seen[c.session.ID].discoveryReservation = r
				transferred = true
			}
		}
		parent, err := d.observationParent(ctx, q, observation)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			// A hold defers this observation, not every ticket from its source.
			failedSources[observation.ConnectionVersionID] = true
			q.log.WarnContext(ctx, "child ticket observation remains pending", slog.Any("error", err))
			continue
		}
		if parent != nil {
			d.queueObservation(q, seen, parent, observation)
			transfer(parent)
			continue
		}
		identity := ticket.Identity{Provider: observation.Provider, Origin: observation.Origin, RemoteID: observation.TicketID}
		session, sessionErr := d.db.GetSessionByTicket(ctx, identity)
		if sessionErr == nil && session.RepoID != observation.RepoID {
			// A source may be configured by multiple projects; its existing
			// binding remains owned by the project that admitted the session.
			warnRejection("other_owning_project", "retained", nil)
			continue
		}
		if observation.SubscriptionID != "" && errors.Is(sessionErr, store.ErrNotFound) {
			if !d.observationSubscriptionCurrent(ctx, observation.SubscriptionID, observation.SubscriptionRevision) {
				warnRejection("subscription_revision", "retained", nil)
				continue
			}
			if observation.RelatedSubscriptionID != "" && !d.observationSubscriptionCurrent(ctx, observation.RelatedSubscriptionID, observation.RelatedSubscriptionRevision) {
				warnRejection("related_subscription_revision", "retained", nil)
				continue
			}
		}
		current, err := d.db.CurrentConnection(ctx, observation.RepoID, store.TicketConnection)
		if err != nil {
			return err
		}
		readCtx := projectContext(ctx, observation.RepoID)
		targetQueue := q
		var actorID int64
		switch {
		case sessionErr == nil:
			if d.prepFailures.held(session.ID, recoveryTime(ctx)) || d.sessionRecoveryHeld(session.ID, recoveryTime(ctx)) {
				continue
			}
			snapshot, err := d.db.GetExecutionSnapshot(ctx, session.ID)
			if err != nil {
				return err
			}
			if snapshot.TicketVersionID != version.ID {
				original, e := d.db.GetConnectionVersion(ctx, snapshot.TicketVersionID)
				if e != nil {
					return e
				}
				if original.Provider != observation.Provider || original.Origin != observation.Origin || original.Destination != observation.Container || snapshot.TicketRemoteID != observation.ContainerID {
					warnRejection("retained_source_mismatch", "retained", nil)
					continue
				}
				version = original
			}
			actorID = snapshot.ActorID
			readCtx = sessionContext(ctx, session.ID)
			copyQueue := *q
			copyQueue.forgeRepo = githubRepo(version.Destination)
			targetQueue = &copyQueue
		case !errors.Is(sessionErr, store.ErrNotFound):
			return sessionErr
		case !current.Enabled || current.ID != version.ID:
			warnRejection("connection_disabled_or_replaced", "retained", nil)
			continue
		}
		readCtx = quotaVersionContext(readCtx, version)
		container, verified := verifiedContainers[version.ID]
		if !verified {
			clients, e := d.connections.Clients(readCtx, version, actorID)
			if e != nil {
				failedSources[observation.ConnectionVersionID] = true
				q.log.WarnContext(ctx, "pending source credentials unavailable")
				continue
			}
			var hit bool
			container, hit, e = cachedContainerIdentity(readCtx, version.ID, actorID)
			if !hit {
				container, e = discoveryCall(readCtx, d, discoveryKey(targetQueue.forgeRepo, "pending-container", 0), 1, func(ctx context.Context) (ticket.Identity, error) {
					return tickContainerIdentity(ctx, clients.Tickets, version.ID, actorID, version.Destination)
				})
			}
			if e != nil {
				failedSources[observation.ConnectionVersionID] = true
				if !d.scopedQuotaDeferred(readCtx, e) {
					q.log.WarnContext(ctx, "pending source container verification deferred", slog.Any("error", e))
				}
				continue
			}
			verifiedContainers[version.ID] = container
		}
		if container.Provider != observation.Provider || container.Origin != observation.Origin || container.RemoteID != observation.ContainerID {
			warnRejection("container_mismatch", "retained", nil)
			continue
		}
		number := mustTicketNumber(observation.TicketKey)
		if observation.Provider == ticket.Linear {
			slot, e := d.db.LocalTicketSlot(readCtx, "issue", identity)
			if e != nil {
				return e
			}
			number = int(slot)
		}
		issue, err := discoveryCall(readCtx, d, discoveryKey(targetQueue.forgeRepo, "pending-ticket", number), 1, func(ctx context.Context) (github.Issue, error) {
			return d.readIssue(ctx, targetQueue.forgeRepo, number)
		})
		if errors.Is(err, ErrDiscoveryDeferred) {
			continue
		}
		if errors.Is(err, github.ErrNotFound) {
			warnRejection("ticket_not_found", "retained", nil)
			continue
		}
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			d.rateLimited(ctx, q.log, recoveryTime(ctx), err)
			if sessionErr == nil {
				d.prepareFailed(ctx, &task{session: session, log: q.log, tickAt: recoveryTime(ctx)}, err)
			}
			q.log.WarnContext(ctx, "pending ticket reread deferred", slog.Any("error", err))
			continue
		}
		state, stateReason = issue.State, issue.StateReason
		observedID := strconv.FormatInt(issue.ID, 10)
		if issue.QualifiedSnapshot != nil {
			observedID = issue.QualifiedSnapshot.Ref.Identity.RemoteID
		}
		if observedID != observation.TicketID {
			warnRejection("ticket_identity_mismatch", "retained", nil)
			continue
		}
		var c *candidate
		if sessionErr == nil {
			ref, err := naming.ParseRef(session.TaskRef)
			if err != nil {
				return err
			}
			c = targetQueue.candidate(session, ref)
			c.issue = issue
			c.resolved = true
		} else {
			c, err = d.sight(readCtx, targetQueue, issue)
			if err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if ticketAdmissionDeferred(err) || d.scopedQuotaDeferred(readCtx, err) {
					q.log.WarnContext(ctx, "ticket observation cannot be admitted through its saved source",
						slog.Int64("project_id", observation.RepoID),
						slog.Int64("connection_version_id", observation.ConnectionVersionID),
						slog.Any("ticket", identity), slog.Any("error", err))
					continue
				}
				return err
			}
		}

		if c != nil {
			if err := d.db.SetSessionNeedsPoll(ctx, c.session.ID); err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				return err
			}
			d.queueObservation(q, seen, c, observation)
			transfer(c)
		} else if issue.State == "closed" {
			if err := d.db.ClearPendingTicketObservation(ctx, observation.ConnectionVersionID, observation.TicketID, observation.Generation); err != nil {
				warnRejection("closed_unadmitted", "retained", err)
				return err
			}
			// Only this processed generation is consumed; a newer one may remain.
			warnRejection("closed_unadmitted", "consumed", nil)
		}

	}
	return nil
}

// Retained sessions always reread through their execution snapshots. Current
// connection disable or replacement blocks new admissions, not saved work.
func (d *Daemon) recoverRetainedSessions(ctx context.Context, q *repoQueue) error {
	current, err := d.db.CurrentConnection(ctx, q.repo.ID, store.TicketConnection)
	if err != nil {
		return err
	}
	sessions, err := d.db.ListRepoSessions(ctx, q.repo.ID)
	if err != nil {
		return err
	}
	for _, session := range sessions {
		snapshot, err := d.db.GetExecutionSnapshot(ctx, session.ID)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		if current.Enabled && snapshot.TicketVersionID == current.ID {
			continue
		}
		// A confirmed closure needs no reread on every listing; reopening is
		// found through normal discovery of the retained session (#1549).
		if d.retainedClosed[session.ID] {
			continue
		}
		if err := d.db.SetSessionNeedsPoll(ctx, session.ID); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
	}
	return nil
}

func (d *Daemon) queueObservation(q *repoQueue, seen map[int64]*candidate, c *candidate, observation store.PendingTicketObservation) {
	source := "ticket_recovery"
	if observation.SubscriptionID != "" {
		source = "webhook"
	}
	if previous := seen[c.session.ID]; previous != nil {
		previous.addSource(source)
		previous.observations = append(previous.observations, observation)
	} else {
		c.addSource(source)
		c.observations = append(c.observations, observation)
		seen[c.session.ID] = c
		q.candidates = append(q.candidates, c)
	}
}

func (d *Daemon) observationParent(ctx context.Context, q *repoQueue, observation store.PendingTicketObservation) (*candidate, error) {
	number := mustTicketNumber(observation.TicketKey)
	if observation.Provider == ticket.Linear {
		slot, e := d.db.LocalTicketSlot(ctx, "issue", ticket.Identity{Provider: observation.Provider, Origin: observation.Origin, RemoteID: observation.TicketID})
		if e != nil {
			return nil, e
		}
		number = int(slot)
	}
	parent, err := d.db.ManagedParentForChild(ctx, q.repo.ID, number)
	graphPlanChild := false
	if errors.Is(err, store.ErrNotFound) {
		parent, err = d.db.GraphPlanParentForChild(ctx, q.repo.ID, number)
		graphPlanChild = err == nil
	}
	if errors.Is(err, store.ErrNotFound) && observation.Provider == ticket.Linear {
		ref := ticket.Ref{Identity: ticket.Identity{Provider: observation.Provider, Origin: observation.Origin, RemoteID: observation.TicketID}, Locator: ticket.Locator{Provider: observation.Provider, Origin: observation.Origin, Container: observation.Container, Key: observation.TicketID}}
		parent, err = d.db.GraphPlanParentForPreparedChild(ctx, q.repo.ID, ref)
	}
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	session, err := d.db.GetSessionByTaskRef(ctx, parent)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	snapshot, err := d.db.GetExecutionSnapshot(ctx, session.ID)
	if err != nil {
		return nil, err
	}

	version, err := d.db.GetConnectionVersion(ctx, snapshot.TicketVersionID)
	if err != nil {
		return nil, err
	}
	if version.Provider != observation.Provider || version.Origin != observation.Origin || version.Destination != observation.Container || snapshot.TicketRemoteID != observation.ContainerID {
		if observation.Provider == ticket.Linear {
			return nil, store.ErrBindingConflict
		}
		return nil, nil
	}
	if observation.Provider == ticket.Linear {
		ref := ticket.Ref{Identity: ticket.Identity{Provider: observation.Provider, Origin: observation.Origin, RemoteID: observation.TicketID}, Locator: ticket.Locator{Provider: observation.Provider, Origin: observation.Origin, Container: observation.Container, Key: observation.TicketID}}
		if err := d.db.CheckTicketBindingSource(ctx, store.TicketBinding{RepoID: q.repo.ID, ConnectionVersionID: observation.ConnectionVersionID, Ref: ref}, version); err != nil {
			return nil, err
		}
	}
	// A live graph Plan story that is a task of its own answers its own
	// comments. Its observation goes straight to the child's session; the
	// parent only keeps the story owed for its next lifecycle sweep, as the
	// listing path does, and is neither woken nor made a candidate. This holds
	// for Linear too: once the parent has handed polling to the child, its own
	// sweep never wakes the child again, so a parent-routed Linear comment on
	// the child was swept and lost.
	if graphPlanChild {
		story, live, err := d.db.GraphPlanStoryAt(ctx, q.repo.ID, number)
		if err != nil {
			return nil, err
		}
		if live && story.Parent == parent {
			_, err := d.db.GetSessionByTicket(ctx, ticket.Identity{Provider: observation.Provider, Origin: observation.Origin, RemoteID: observation.TicketID})
			if err == nil {
				if err := d.db.MarkStoryDiscoveryPending(ctx, session.ID, number); err != nil {
					return nil, err
				}
				return nil, nil
			}
			if !errors.Is(err, store.ErrNotFound) {
				return nil, err
			}
		}
	}
	clients, err := d.connections.Clients(ctx, version, snapshot.ActorID)
	if err != nil {
		return nil, err
	}
	verified, err := discoveryCall(sessionContext(ctx, session.ID), d, discoveryKey(githubRepo(version.Destination), "recovery-child", number), 1, func(ctx context.Context) (ticket.Snapshot, error) {
		key := strconv.Itoa(number)
		if version.Provider == ticket.Linear {
			id, e := d.db.TicketIdentityForSlot(ctx, "issue", int64(number))
			if e != nil {
				return ticket.Snapshot{}, e
			}
			key = id.RemoteID
		}
		return clients.Tickets.Resolve(ctx, ticket.Locator{Provider: version.Provider, Origin: version.Origin, Container: version.Destination, Key: key})
	})
	if err != nil {
		return nil, err
	}
	if verified.Ref.Identity != (ticket.Identity{Provider: observation.Provider, Origin: observation.Origin, RemoteID: observation.TicketID}) || verified.Ref.Locator.Container != observation.Container {
		return nil, store.ErrTicketIdentityConflict
	}
	if err := d.db.MarkStoryDiscoveryPending(ctx, session.ID, number); err != nil {
		return nil, err
	}
	if err := d.db.SetSessionNeedsPoll(ctx, session.ID); err != nil {
		return nil, err
	}
	ref, err := naming.ParseRef(session.TaskRef)
	if err != nil {
		return nil, err
	}
	c := q.candidate(session, ref)
	c.forgeRepo = githubRepo(version.Destination)
	return c, nil
}

func (d *Daemon) clearTicketObservations(ctx context.Context, t *task) {
	for _, observation := range t.observations {
		if err := d.db.ClearPendingTicketObservation(ctx, observation.ConnectionVersionID, observation.TicketID, observation.Generation); err != nil {
			t.recordWorkerError(err)
			t.log.WarnContext(ctx, "ticket observation remains pending after drain", slog.Any("error", err))
		}
	}
}

// Each source gets a bounded round-robin pass. Failed or stale signals cannot
// permanently hide later tickets or another project's recovery observations.
// These offsets are scheduling hints only; durable generations own consumption.
func (d *Daemon) rotateTicketObservations(pending []store.PendingTicketObservation) []store.PendingTicketObservation {
	if d.pendingObservationCursor == nil {
		d.pendingObservationCursor = make(map[int64]int)
	}
	sources := make(map[int64][]store.PendingTicketObservation)
	var versions []int64
	for _, observation := range pending {
		if _, exists := sources[observation.ConnectionVersionID]; !exists {
			versions = append(versions, observation.ConnectionVersionID)
		}
		sources[observation.ConnectionVersionID] = append(sources[observation.ConnectionVersionID], observation)
	}
	slices.Sort(versions)
	var out []store.PendingTicketObservation
	for _, version := range versions {
		observations := sources[version]
		offset := d.pendingObservationCursor[version] % len(observations)
		count := min(recoveryPageSize, len(observations))
		for index := range count {
			out = append(out, observations[(offset+index)%len(observations)])
		}
		advance := count
		if observations[0].Provider == ticket.Linear {
			advance = 1
		}
		d.pendingObservationCursor[version] = (offset + advance) % len(observations)
	}
	return out
}

// Saved sessions keep their original binding; new webhook admission must still
// match both the authenticating subscription and any related destination.
func (d *Daemon) observationSubscriptionCurrent(ctx context.Context, id string, revision int64) bool {
	sub, err := d.db.GetTicketSubscription(ctx, id)
	if err != nil || !sub.DesiredEnabled || sub.Revision != revision {
		return false
	}
	current, err := d.db.CurrentConnection(ctx, sub.RepoID, store.TicketConnection)
	return err == nil && current.Enabled && current.ID == sub.ConnectionVersionID && current.Provider == sub.Provider && current.Origin == sub.Origin && current.Destination == sub.Container
}

// Only confirmed access/lookup refusals are local to admission. Cancellation,
// quota and infrastructure failures retain the caller's existing handling.
func ticketAdmissionDeferred(err error) bool {
	var quota *ticket.RateLimitError
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) ||
		errors.Is(err, github.ErrRateLimited) || errors.As(err, &quota) {
		return false
	}
	var failure *ticket.Failure
	return errors.Is(err, github.ErrNotFound) || errors.Is(err, github.ErrForbidden) ||
		errors.Is(err, github.ErrUnauthorized) ||
		(errors.As(err, &failure) && failure.Kind == ticket.Refused) ||
		errors.Is(err, store.ErrBindingConflict) || errors.Is(err, store.ErrConnectionConflict) ||
		errors.Is(err, store.ErrTicketIdentityConflict) || errors.Is(err, store.ErrConnectionDisabled) ||
		errors.Is(err, store.ErrApproverMissing) || errors.Is(err, store.ErrApproverConflict) ||
		errors.Is(err, store.ErrApproverUnauthorized)
}
