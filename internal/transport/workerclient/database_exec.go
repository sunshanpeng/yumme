package workerclient

import (
	"context"
	"strconv"
	"time"

	platformv1 "github.com/sunshanpeng/yumme/gen/go/platform/v1"
	"github.com/sunshanpeng/yumme/internal/infra/kubeexec"
	"github.com/sunshanpeng/yumme/internal/lib/workerprotocol"
	"google.golang.org/protobuf/proto"
)

// Optional capability interfaces implemented by workerexec.Executor when the
// node enables managed databases or the container web terminal. The worker
// client degrades gracefully when the connected executor lacks them.
type DatabaseExecutor interface {
	HandleDatabaseCommand(ctx context.Context, command *platformv1.WorkerDatabaseCommand) (*platformv1.WorkerDatabaseObservation, error)
}

type ExecCommandExecutor interface {
	HandleExecCommand(ctx context.Context, command *platformv1.WorkerExecCommand, emit kubeexec.EmitFunc) error
	CloseExecSessions()
}

const databaseApplyTimeout = 10 * time.Minute

// handleDatabaseCommand applies one managed database command asynchronously
// and sends the observation back over the Connect stream. The gateway
// re-dispatches non-converged commands, so delivery is at-least-once; the
// active-execution table deduplicates concurrent redeliveries of the same
// (database, generation, action) while one apply is in flight.
func (c *WorkerClient) handleDatabaseCommand(ctx context.Context, command *platformv1.WorkerDatabaseCommand, outbound chan<- *platformv1.WorkerEnvelope) error {
	if command == nil || command.WorkspaceId == "" || command.DatabaseId == "" || command.Generation < 1 || command.Action == "" {
		return workerprotocol.ErrProtocol
	}
	executor, ok := c.config.Executor.(DatabaseExecutor)
	if !ok {
		// Capability not wired on this build/node: report once and keep the
		// stream alive; the control plane converges when a capable node exists.
		c.report(workerprotocol.ErrProtocol)
		return nil
	}
	command = proto.Clone(command).(*platformv1.WorkerDatabaseCommand)
	key := "database:" + command.DatabaseId + ":" + strconv.FormatInt(command.Generation, 10) + ":" + command.Action
	c.mu.Lock()
	if c.active[key] || len(c.active) >= c.config.MaxExecutions {
		c.mu.Unlock()
		return nil
	}
	c.active[key] = true
	c.mu.Unlock()
	go func() {
		defer func() { c.mu.Lock(); delete(c.active, key); c.mu.Unlock() }()
		work, cancel := context.WithTimeout(ctx, databaseApplyTimeout)
		defer cancel()
		observation, err := executor.HandleDatabaseCommand(work, command)
		if work.Err() != nil {
			return
		}
		if observation == nil {
			// Apply failed outright or returned nothing: report FAILED so the
			// control plane does not wait for a converged state forever.
			observation = &platformv1.WorkerDatabaseObservation{WorkspaceId: command.WorkspaceId, DatabaseId: command.DatabaseId, Generation: command.Generation, State: "FAILED", ErrorCode: "EXEC_FAILED", CollectedUnixMilli: time.Now().UnixMilli()}
		}
		if err != nil && observation.ErrorCode == "" {
			observation.ErrorCode = "EXEC_FAILED"
		}
		select {
		case <-ctx.Done():
		case outbound <- &platformv1.WorkerEnvelope{Payload: &platformv1.WorkerEnvelope_DatabaseObservation{DatabaseObservation: observation}}:
		}
	}()
	return nil
}

// handleExecCommand feeds one container web terminal command to the exec
// session manager. OPEN returns immediately (the pods/exec stream runs on a
// background goroutine); STDIN is bounded by the manager's write timeout, so
// inline handling cannot stall the receive loop beyond that.
func (c *WorkerClient) handleExecCommand(ctx context.Context, command *platformv1.WorkerExecCommand, outbound chan<- *platformv1.WorkerEnvelope) error {
	if command == nil || command.SessionId == "" || command.Kind == "" {
		return workerprotocol.ErrProtocol
	}
	executor, ok := c.config.Executor.(ExecCommandExecutor)
	if !ok {
		// Capability not wired: emit a terminal EXIT so the browser session
		// ends cleanly instead of waiting forever.
		return c.sendExecOutput(ctx, &platformv1.WorkerExecOutput{SessionId: command.SessionId, Kind: "EXIT", ExitCode: -1, ErrorCode: "UNAVAILABLE"}, outbound)
	}
	emit := func(out *platformv1.WorkerExecOutput) error {
		return c.sendExecOutput(ctx, out, outbound)
	}
	return executor.HandleExecCommand(ctx, command, emit)
}

func (c *WorkerClient) sendExecOutput(ctx context.Context, out *platformv1.WorkerExecOutput, outbound chan<- *platformv1.WorkerEnvelope) error {
	if out == nil || out.SessionId == "" {
		return workerprotocol.ErrProtocol
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case outbound <- &platformv1.WorkerEnvelope{Payload: &platformv1.WorkerEnvelope_ExecOutput{ExecOutput: out}}:
		return nil
	}
}
