// Package grpc — gRPC API транспорта (и REST через gRPC-Gateway).
package grpc

import (
	"context"

	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	grpclib "google.golang.org/grpc"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"surgut-transit/internal/model"
	"surgut-transit/internal/service/simulator"
	"surgut-transit/internal/service/transit"
	"surgut-transit/pkg/errs"
	pb "surgut-transit/pkg/generated/api/v1/transit"
	"surgut-transit/pkg/geo"
)

type TransitHandler struct {
	pb.UnimplementedTransitServiceServer
	service *transit.Service
}

func NewTransitHandler(service *transit.Service) *TransitHandler {
	return &TransitHandler{service: service}
}

func (h *TransitHandler) Register(s *grpclib.Server) {
	pb.RegisterTransitServiceServer(s, h)
}

func (h *TransitHandler) RegisterGateway(ctx context.Context, mux *runtime.ServeMux, endpoint string, opts []grpclib.DialOption) error {
	return pb.RegisterTransitServiceHandlerFromEndpoint(ctx, mux, endpoint, opts)
}

func (h *TransitHandler) GetNetwork(context.Context, *pb.GetNetworkRequest) (*pb.Network, error) {
	n := h.service.Network()

	return &pb.Network{
		Bbox:         &pb.BBox{South: n.BBox.South, West: n.BBox.West, North: n.BBox.North, East: n.BBox.East},
		Nodes:        int32(n.Nodes),
		Edges:        int32(n.Edges),
		Source:       n.Source,
		OsmTimestamp: n.Timestamp,
		Center:       latLng(geo.Point{Lat: (n.BBox.South + n.BBox.North) / 2, Lon: (n.BBox.West + n.BBox.East) / 2}),
	}, nil
}

func (h *TransitHandler) ListRoutes(_ context.Context, req *pb.ListRoutesRequest) (*pb.ListRoutesResponse, error) {
	withPath := req.WithPath == nil || req.GetWithPath()
	routes := h.service.Routes()
	resp := &pb.ListRoutesResponse{Routes: make([]*pb.Route, 0, len(routes))}
	for _, r := range routes {
		resp.Routes = append(resp.Routes, toRoute(r, withPath))
	}

	return resp, nil
}

func (h *TransitHandler) GetRoute(_ context.Context, req *pb.GetRouteRequest) (*pb.Route, error) {
	r, err := h.service.Route(req.GetId())
	if err != nil {
		return nil, err
	}

	return toRoute(r, true), nil
}

func (h *TransitHandler) ListVehicles(_ context.Context, req *pb.ListVehiclesRequest) (*pb.VehiclesSnapshot, error) {
	vehicles, err := h.service.Vehicles(req.GetRouteId())
	if err != nil {
		return nil, err
	}

	snap := &pb.VehiclesSnapshot{TickMs: h.service.TickMS(), Vehicles: make([]*pb.Vehicle, 0, len(vehicles))}
	for _, v := range vehicles {
		snap.Vehicles = append(snap.Vehicles, h.toVehicle(v))
		if snap.At == nil || v.UpdatedAt.After(snap.At.AsTime()) {
			snap.At = timestamppb.New(v.UpdatedAt)
		}
	}

	return snap, nil
}

func (h *TransitHandler) StreamVehicles(req *pb.StreamVehiclesRequest, stream grpclib.ServerStreamingServer[pb.VehiclesSnapshot]) error {
	err := h.service.Watch(stream.Context(), req.GetRouteId(), func(s simulator.Snapshot) error {
		snap := &pb.VehiclesSnapshot{
			At:       timestamppb.New(s.At),
			TickMs:   h.service.TickMS(),
			Vehicles: make([]*pb.Vehicle, 0, len(s.Vehicles)),
		}
		for _, v := range s.Vehicles {
			snap.Vehicles = append(snap.Vehicles, h.toVehicle(v))
		}

		return stream.Send(snap)
	})
	// у потоков нет unary-интерсептора ошибок: переводим доменные ошибки здесь
	if apiErr, ok := err.(errs.APIError); ok {
		return status.Convert(apiErr.GetAPIError()).Err()
	}

	return err
}

func (h *TransitHandler) toVehicle(v model.Vehicle) *pb.Vehicle {
	out := &pb.Vehicle{
		Id:             v.ID,
		RouteId:        v.RouteID,
		Plate:          v.Plate,
		Position:       latLng(v.Position),
		Bearing:        v.Bearing,
		SpeedKmh:       v.SpeedMS * 3.6,
		Status:         string(v.Status),
		Laps:           int32(v.Laps),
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

func toRoute(r *model.Route, withPath bool) *pb.Route {
	out := &pb.Route{
		Id:       r.ID,
		Number:   r.Number,
		Name:     r.Name,
		Color:    r.Color,
		LengthM:  r.Length(),
		Vehicles: int32(r.Vehicles),
		Stops:    make([]*pb.Stop, 0, len(r.Stops)),
	}
	if withPath {
		out.Path = make([]*pb.LatLng, 0, len(r.Line.Points))
		for _, p := range r.Line.Points {
			out.Path = append(out.Path, latLng(p))
		}
	}
	for _, s := range r.Stops {
		out.Stops = append(out.Stops, &pb.Stop{Id: s.ID, Name: s.Name, Position: latLng(s.Position), DistanceM: s.Distance})
	}

	return out
}

func latLng(p geo.Point) *pb.LatLng {
	return &pb.LatLng{Lat: p.Lat, Lng: p.Lon}
}
