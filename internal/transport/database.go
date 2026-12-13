package transport

import (
	"context"
	"errors"
	"net/http"

	"connectrpc.com/connect"
	platformv1 "github.com/sunshanpeng/yumme/gen/go/platform/v1"
	"github.com/sunshanpeng/yumme/gen/go/platform/v1/platformv1connect"
	"github.com/sunshanpeng/yumme/internal/domains/authorization"
	"github.com/sunshanpeng/yumme/internal/domains/database"
	"go.uber.org/zap"
)

// DatabaseHandler adapts the managed database domain onto the public
// ConnectRPC surface. Credential reads are audited reveals: passwords only
// leave the control plane through RevealDatabaseCredentials.
type DatabaseHandler struct {
	Databases *database.Service
	Log       *zap.Logger
}

func NewDatabaseHandler(service *database.Service, log *zap.Logger, opts ...connect.HandlerOption) (string, http.Handler) {
	return platformv1connect.NewDatabaseServiceHandler(&DatabaseHandler{Databases: service, Log: log}, append(opts, connect.WithCodec(StrictJSONCodec{}), connect.WithInterceptors(ValidationInterceptor()))...)
}

func databaseError(log *zap.Logger, err error) error {
	if errors.Is(err, database.ErrNoReadyNode) {
		return connect.NewError(connect.CodeFailedPrecondition, err)
	}
	return RPCError(log, err)
}

func managedDatabaseMessage(v database.Database) *platformv1.ManagedDatabase {
	return &platformv1.ManagedDatabase{
		Id: v.ID, WorkspaceId: v.WorkspaceID, Name: v.Name, Engine: v.Engine, Version: v.Version,
		DesiredState: v.DesiredState, ObservedState: v.ObservedState,
		StorageSizeGib: v.StorageSize, CpuMillis: v.CPUMillis, MemoryMib: v.MemoryMib,
		Username: v.Username, DatabaseName: v.DatabaseName,
		ServiceHost: v.ServiceHost, ServicePort: v.ServicePort,
		Generation: v.Generation, LastError: v.LastError, LastObservedAt: optionalTimestamp(v.LastObserved),
		CreatedAt: timestamp(v.CreatedAt), UpdatedAt: timestamp(v.UpdatedAt),
	}
}

func (h *DatabaseHandler) CreateDatabase(ctx context.Context, r *connect.Request[platformv1.CreateDatabaseRequest]) (*connect.Response[platformv1.CreateDatabaseResponse], error) {
	p, e := authorization.FromContext(ctx)
	if e != nil {
		return nil, databaseError(h.Log, e)
	}
	v, e := h.Databases.Create(ctx, p, r.Msg.WorkspaceId, database.CreateInput{
		Name: r.Msg.Name, Engine: r.Msg.Engine, Version: r.Msg.Version,
		StorageSizeGib: r.Msg.StorageSizeGib, CpuMillis: r.Msg.CpuMillis, MemoryMib: r.Msg.MemoryMib,
		DatabaseName: r.Msg.DatabaseName,
	})
	if e != nil {
		return nil, databaseError(h.Log, e)
	}
	return connect.NewResponse(&platformv1.CreateDatabaseResponse{Database: managedDatabaseMessage(v)}), nil
}

func (h *DatabaseHandler) GetDatabase(ctx context.Context, r *connect.Request[platformv1.GetDatabaseRequest]) (*connect.Response[platformv1.GetDatabaseResponse], error) {
	p, e := authorization.FromContext(ctx)
	if e != nil {
		return nil, databaseError(h.Log, e)
	}
	v, e := h.Databases.Get(ctx, p, r.Msg.WorkspaceId, r.Msg.DatabaseId)
	if e != nil {
		return nil, databaseError(h.Log, e)
	}
	return connect.NewResponse(&platformv1.GetDatabaseResponse{Database: managedDatabaseMessage(v)}), nil
}

func (h *DatabaseHandler) ListDatabases(ctx context.Context, r *connect.Request[platformv1.ListDatabasesRequest]) (*connect.Response[platformv1.ListDatabasesResponse], error) {
	p, e := authorization.FromContext(ctx)
	if e != nil {
		return nil, databaseError(h.Log, e)
	}
	v, nextCursor, e := h.Databases.List(ctx, p, r.Msg.WorkspaceId, int(r.Msg.Limit), r.Msg.Cursor)
	if e != nil {
		return nil, databaseError(h.Log, e)
	}
	response := &platformv1.ListDatabasesResponse{NextCursor: nextCursor}
	for _, item := range v {
		response.Databases = append(response.Databases, managedDatabaseMessage(item))
	}
	return connect.NewResponse(response), nil
}

func (h *DatabaseHandler) RevealDatabaseCredentials(ctx context.Context, r *connect.Request[platformv1.RevealDatabaseCredentialsRequest]) (*connect.Response[platformv1.RevealDatabaseCredentialsResponse], error) {
	p, e := authorization.FromContext(ctx)
	if e != nil {
		return nil, databaseError(h.Log, e)
	}
	v, e := h.Databases.RevealCredentials(ctx, p, r.Msg.WorkspaceId, r.Msg.DatabaseId)
	if e != nil {
		return nil, databaseError(h.Log, e)
	}
	return connect.NewResponse(&platformv1.RevealDatabaseCredentialsResponse{Username: v.Username, Password: v.Password, DatabaseName: v.DatabaseName, Host: v.Host, Port: v.Port, ConnectionUrl: v.ConnectionURL}), nil
}

func (h *DatabaseHandler) ChangeDatabaseState(ctx context.Context, r *connect.Request[platformv1.ChangeDatabaseStateRequest]) (*connect.Response[platformv1.ChangeDatabaseStateResponse], error) {
	p, e := authorization.FromContext(ctx)
	if e != nil {
		return nil, databaseError(h.Log, e)
	}
	v, e := h.Databases.ChangeState(ctx, p, r.Msg.WorkspaceId, r.Msg.DatabaseId, r.Msg.Action)
	if e != nil {
		return nil, databaseError(h.Log, e)
	}
	return connect.NewResponse(&platformv1.ChangeDatabaseStateResponse{Database: managedDatabaseMessage(v)}), nil
}

func (h *DatabaseHandler) DeleteDatabase(ctx context.Context, r *connect.Request[platformv1.DeleteDatabaseRequest]) (*connect.Response[platformv1.DeleteDatabaseResponse], error) {
	p, e := authorization.FromContext(ctx)
	if e != nil {
		return nil, databaseError(h.Log, e)
	}
	v, e := h.Databases.Delete(ctx, p, r.Msg.WorkspaceId, r.Msg.DatabaseId, r.Msg.DeleteVolume, r.Msg.ConfirmName)
	if e != nil {
		return nil, databaseError(h.Log, e)
	}
	return connect.NewResponse(&platformv1.DeleteDatabaseResponse{Database: managedDatabaseMessage(v)}), nil
}
