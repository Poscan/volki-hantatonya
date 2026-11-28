package grpc

import (
	"context"

	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"github.com/rs/zerolog"
	grpclib "google.golang.org/grpc"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"surgut-transit/internal/helper"
	vehiclemodel "surgut-transit/internal/model/vehicle"
	"surgut-transit/internal/service/transit"
	"surgut-transit/pkg/errs"
	pb "surgut-transit/pkg/generated/api/api/transit/v1"
	"surgut-transit/pkg/geo"
)

// TransitAPIHandler — клиентское API карты: дорожная сеть, маршруты и автобусы.
type TransitAPIHandler struct {
	pb.UnimplementedTransitServiceServer
	logger  *zerolog.Logger
	service *transit.Service
}

func NewTransitAPIHandler(logger *zerolog.Logger, service *transit.Service) *TransitAPIHandler {
	return &TransitAPIHandler{logger: logger, service: service}
}

func (h *TransitAPIHandler) Register(s *grpclib.Server) {
	pb.RegisterTransitServiceServer(s, h)
}

func (h *TransitAPIHandler) RegisterGateway(ctx context.Context, mux *runtime.ServeMux, endpoint string, opts []grpclib.DialOption) error {
	return pb.RegisterTransitServiceHandlerFromEndpoint(ctx, mux, endpoint, opts)
}

func (h *TransitAPIHandler) GetNetwork(context.Context, *pb.GetNetworkRequest) (*pb.Network, error) {
	n := h.service.Network()

	return &pb.Network{
		Bbox:         &pb.BBox{South: n.BBox.South, West: n.BBox.West, North: n.BBox.North, East: n.BBox.East},
		Nodes:        int32(n.Nodes), //nolint:gosec // узлов графа меньше 2^31
		Edges:        int32(n.Edges), //nolint:gosec // рёбер графа меньше 2^31
		Source:       n.Source,
		OsmTimestamp: n.Timestamp,
		Center:       helper.ToProtoLatLng(geo.Point{Lat: (n.BBox.South + n.BBox.North) / 2, Lon: (n.BBox.West + n.BBox.East) / 2}),
	}, nil
}

func (h *TransitAPIHandler) ListRoutes(_ context.Context, req *pb.ListRoutesRequest) (*pb.ListRoutesResponse, error) {
	withPath := req.WithPath == nil || req.GetWithPath()
	routes := h.service.Routes()
	resp := &pb.ListRoutesResponse{Routes: make([]*pb.Route, 0, len(routes))}
	for _, r := range routes {
		resp.Routes = append(resp.Routes, helper.ToProtoRoute(r, withPath))
	}

	return resp, nil
}

func (h *TransitAPIHandler) GetRoute(_ context.Context, req *pb.GetRouteRequest) (*pb.Route, error) {
	r, err := h.service.Route(req.GetId())
	if err != nil {
		return nil, err
	}

	return helper.ToProtoRoute(r, true), nil
}

func (h *TransitAPIHandler) ListVehicles(_ context.Context, req *pb.ListVehiclesRequest) (*pb.VehiclesSnapshot, error) {
	snap, err := h.service.Vehicles(req.GetRouteId())
	if err != nil {
		return nil, err
	}

	return h.toSnapshot(snap), nil
}

func (h *TransitAPIHandler) StreamVehicles(req *pb.StreamVehiclesRequest, stream grpclib.ServerStreamingServer[pb.VehiclesSnapshot]) error {
	err := h.service.Watch(stream.Context(), req.GetRouteId(), func(s vehiclemodel.Snapshot) error {
		return stream.Send(h.toSnapshot(s))
	})
	// у потоков нет unary-интерсептора ошибок: переводим доменные ошибки здесь
	if apiErr, ok := err.(errs.APIError); ok {
		return status.Convert(apiErr.GetAPIError()).Err()
	}

	return err
}

func (h *TransitAPIHandler) toSnapshot(s vehiclemodel.Snapshot) *pb.VehiclesSnapshot {
	snap := &pb.VehiclesSnapshot{
		At:           timestamppb.New(s.At),
		SimulationAt: timestamppb.New(s.SimulationAt),
		TickMs:       h.service.TickMS(),
		Vehicles:     make([]*pb.Vehicle, 0, len(s.Vehicles)),
	}
	for _, vehicle := range s.Vehicles {
		snap.Vehicles = append(snap.Vehicles, h.toVehicle(vehicle))
	}

	return snap
}

// toVehicle — автобус с номером маршрута, прогрессом круга и следующей остановкой.
func (h *TransitAPIHandler) toVehicle(v vehiclemodel.Vehicle) *pb.Vehicle {
	out := &pb.Vehicle{
		Id:             v.ID,
		RouteId:        v.RouteID,
		Plate:          v.Plate,
		Position:       helper.ToProtoLatLng(v.Position),
		Bearing:        v.Bearing,
		SpeedKmh:       v.SpeedMS * 3.6,
		Status:         string(v.Status),
		Laps:           int32(v.Laps), //nolint:gosec // кругов за время работы немного
		GpsUnavailable: v.GPSUnavailable,
	}
	if r, err := h.service.Route(v.RouteID); err == nil {
		out.RouteNumber = r.Number
		if l := r.Length(); l > 0 {
			out.Progress = v.Distance / l
		}
		if v.NextStop >= 0 && v.NextStop < len(r.Stops) {
			out.NextStopId = r.Stops[v.NextStop].ID
			out.NextStopName = r.Stops[v.NextStop].Name
		}
	}

	return out
}
