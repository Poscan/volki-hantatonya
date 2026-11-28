package helper

import (
	routemodel "surgut-transit/internal/model/route"
	pb "surgut-transit/pkg/generated/api/api/transit/v1"
	"surgut-transit/pkg/geo"
)

// ToProtoLatLng переводит точку в proto-сообщение.
func ToProtoLatLng(p geo.Point) *pb.LatLng {
	return &pb.LatLng{Lat: p.Lat, Lng: p.Lon}
}

// ToProtoRoute переводит маршрут в proto-сообщение; withPath — с путём по улицам.
func ToProtoRoute(r *routemodel.Route, withPath bool) *pb.Route {
	out := &pb.Route{
		Id:       r.ID,
		Number:   r.Number,
		Name:     r.Name,
		Color:    r.Color,
		LengthM:  r.Length(),
		Vehicles: int32(r.Vehicles), //nolint:gosec // автобусов на маршруте единицы
		Stops:    make([]*pb.Stop, 0, len(r.Stops)),
	}
	if withPath {
		out.Path = make([]*pb.LatLng, 0, len(r.Line.Points))
		for _, p := range r.Line.Points {
			out.Path = append(out.Path, ToProtoLatLng(p))
		}
	}
	for _, s := range r.Stops {
		out.Stops = append(out.Stops, &pb.Stop{Id: s.ID, Name: s.Name, Position: ToProtoLatLng(s.Position), DistanceM: s.Distance})
	}

	return out
}
