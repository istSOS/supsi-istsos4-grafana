package frames

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/ist-sos4/ist-sos4-grafana/pkg/models"
	"github.com/ist-sos4/ist-sos4-grafana/pkg/sensorthings"
)

func TestTransformObservationsFrame(t *testing.T) {
	response := &sensorthings.Response{
		Value: []json.RawMessage{
			json.RawMessage(`{"@iot.id":1,"phenomenonTime":"2026-01-02T03:04:05Z","result":12.5}`),
			json.RawMessage(`{"@iot.id":2,"phenomenonTime":"2026-01-02T03:05:05Z","result":"13.5"}`),
		},
	}

	frames, err := Transform(response, models.IstSOS4Query{
		Entity: models.EntityObservations,
		Alias:  "Temperature",
		RefID:  "A",
	})
	if err != nil {
		t.Fatal(err)
	}

	if len(frames) != 1 {
		t.Fatalf("expected one frame, got %d", len(frames))
	}
	frame := frames[0]
	if frame.Name != "Temperature" {
		t.Fatalf("unexpected frame name %q", frame.Name)
	}
	if len(frame.Fields) != 2 {
		t.Fatalf("expected 2 fields, got %d", len(frame.Fields))
	}

	times := frame.Fields[0].At(0).(time.Time)
	if !times.Equal(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)) {
		t.Fatalf("unexpected first timestamp %s", times)
	}

	value := frame.Fields[1].At(1).(float64)
	if value != 13.5 {
		t.Fatalf("unexpected second value %f", value)
	}
}

func TestTransformObservationSeriesSortsTimesAndValuesTogether(t *testing.T) {
	observations := []json.RawMessage{
		json.RawMessage(`{"phenomenonTime":"2026-07-20T12:00:00Z","result":30}`),
		json.RawMessage(`{"phenomenonTime":"2026-07-20T11:00:00Z","result":20}`),
		json.RawMessage(`{"phenomenonTime":"2026-07-20T10:00:00Z","result":10}`),
		json.RawMessage(`{"phenomenonTime":"2026-07-20T11:00:00Z","result":21}`),
	}
	expanded, err := json.Marshal(map[string]any{
		"@iot.id": 1, "name": "Water level", "Observations": observations,
	})
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name     string
		query    models.IstSOS4Query
		response *sensorthings.Response
	}{
		{
			name:     "direct observations",
			query:    models.IstSOS4Query{Entity: models.EntityObservations},
			response: &sensorthings.Response{Value: observations},
		},
		{
			name: "custom expanded observations",
			query: models.IstSOS4Query{
				Entity:     models.EntityDatastreams,
				Expression: `/Datastreams?$select=@iot.id,name&$expand=Observations($select=result,phenomenonTime;$orderby=phenomenonTime desc;$top=2000)`,
			},
			response: &sensorthings.Response{Value: []json.RawMessage{expanded}},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			frames, err := Transform(test.response, test.query)
			if err != nil {
				t.Fatal(err)
			}
			if len(frames) != 1 {
				t.Fatalf("expected one frame, got %d", len(frames))
			}
			frame := frames[0]
			if frame.Rows() != 4 {
				t.Fatalf("expected all four observations, got %d", frame.Rows())
			}
			for index, hour := range []int{10, 11, 11, 12} {
				wantTime := time.Date(2026, 7, 20, hour, 0, 0, 0, time.UTC)
				if got := frame.Fields[0].At(index).(time.Time); !got.Equal(wantTime) {
					t.Fatalf("row %d timestamp = %s, want %s", index, got, wantTime)
				}
				wantValue := []float64{10, 20, 21, 30}[index]
				if got := frame.Fields[1].At(index).(float64); got != wantValue {
					t.Fatalf("row %d value = %f, want %f", index, got, wantValue)
				}
			}
		})
	}
}

func TestTransformObservationSeriesSortsBySelectedIntervalEndpoint(t *testing.T) {
	response := &sensorthings.Response{Value: []json.RawMessage{
		json.RawMessage(`{"phenomenonTime":"2026-07-20T09:00:00Z/2026-07-20T12:00:00Z","result":1}`),
		json.RawMessage(`{"phenomenonTime":"2026-07-20T10:00:00Z/2026-07-20T11:00:00Z","result":2}`),
	}}
	for _, endpoint := range []string{"start", "end"} {
		t.Run(endpoint, func(t *testing.T) {
			frames, err := Transform(response, models.IstSOS4Query{
				Entity: models.EntityObservations, PhenomenonTimeEndpoint: endpoint,
			})
			if err != nil {
				t.Fatal(err)
			}
			frame := frames[0]
			first := frame.Fields[0].At(0).(time.Time)
			second := frame.Fields[0].At(1).(time.Time)
			if !first.Before(second) {
				t.Fatalf("timestamps are not ascending: %s, %s", first, second)
			}
			wantFirstValue := float64(1)
			if endpoint == "end" {
				wantFirstValue = 2
			}
			if got := frame.Fields[1].At(0).(float64); got != wantFirstValue {
				t.Fatalf("first value = %f, want %f", got, wantFirstValue)
			}
		})
	}
}

func TestTransformObservationPhenomenonTimeIntervalEndpoint(t *testing.T) {
	response := &sensorthings.Response{Value: []json.RawMessage{
		json.RawMessage(`{"@iot.id":1,"phenomenonTime":"2025-06-06T10:00:00Z/2026-08-20T08:56:00Z","result":12.5}`),
	}}

	tests := []struct {
		name     string
		endpoint string
		want     time.Time
	}{
		{name: "end is the default", want: time.Date(2026, 8, 20, 8, 56, 0, 0, time.UTC)},
		{name: "end explicitly", endpoint: "end", want: time.Date(2026, 8, 20, 8, 56, 0, 0, time.UTC)},
		{name: "start", endpoint: "start", want: time.Date(2025, 6, 6, 10, 0, 0, 0, time.UTC)},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			frames, err := Transform(response, models.IstSOS4Query{
				Entity: models.EntityObservations, PhenomenonTimeEndpoint: test.endpoint,
			})
			if err != nil {
				t.Fatal(err)
			}
			got := frames[0].Fields[0].At(0).(time.Time)
			if !got.Equal(test.want) {
				t.Fatalf("unexpected timestamp %s, want %s", got, test.want)
			}
		})
	}
}

func TestTransformBasicEntityFrame(t *testing.T) {
	response := &sensorthings.Response{Value: []json.RawMessage{
		json.RawMessage(`{"@iot.id":7,"name":"Station","description":"Weather station"}`),
	}}

	frames, err := Transform(response, models.IstSOS4Query{Entity: models.EntityThings, RefID: "B"})
	if err != nil {
		t.Fatal(err)
	}
	frame := frames[0]
	if frame.RefID != "B" {
		t.Fatalf("unexpected ref id %q", frame.RefID)
	}
	if got := frame.Fields[0].At(0).(int64); got != 7 {
		t.Fatalf("unexpected thing id %d", got)
	}
	if got := frame.Fields[1].At(0).(string); got != "Station" {
		t.Fatalf("unexpected thing name %q", got)
	}
}

func TestTransformVariableFrame(t *testing.T) {
	response := &sensorthings.Response{Value: []json.RawMessage{
		json.RawMessage(`{"@iot.id":12,"name":"Temperature"}`),
		json.RawMessage(`{"@iot.id":13}`),
	}}

	frames, err := Transform(response, models.IstSOS4Query{
		Entity: models.EntityDatastreams, QueryType: "variable", RefID: "VariableQuery",
	})
	if err != nil {
		t.Fatal(err)
	}
	frame := frames[0]
	if got := frame.Fields[0].At(0).(string); got != "Temperature" {
		t.Fatalf("unexpected variable text %q", got)
	}
	if got := frame.Fields[0].At(1).(string); got != "13" {
		t.Fatalf("unexpected fallback variable text %q", got)
	}
	if got := frame.Fields[1].At(0).(string); got != "12" {
		t.Fatalf("unexpected variable value %q", got)
	}
}

func TestTransformCustomDatastreamQueryUsesDatastreamNamesForSeries(t *testing.T) {
	response := &sensorthings.Response{Value: []json.RawMessage{
		json.RawMessage(`{
			"@iot.id": 172,
			"name": "Air temperature",
			"unitOfMeasurement": {
				"name": "degree Celsius",
				"symbol": "°C",
				"definition": "http://unitsofmeasure.org/ucum.html#para-30"
			},
			"Observations": [
				{"phenomenonTime": "2026-07-20T10:00:00Z", "result": 21.5},
				{"phenomenonTime": "2026-07-20T11:00:00Z", "result": 22.0}
			]
		}`),
		json.RawMessage(`{
			"@iot.id": 186,
			"name": "Relative humidity",
			"unitOfMeasurement": {"symbol": "%"},
			"Observations": [
				{"phenomenonTime": "2026-07-20T10:00:00Z", "result": 61.0},
				{"phenomenonTime": "2026-07-20T11:00:00Z", "result": 60.0}
			]
		}`),
	}}

	frames, err := Transform(response, models.IstSOS4Query{
		Entity:     models.EntityDatastreams,
		Expression: `$expand=Observations($select=result,phenomenonTime;$top=10000)`,
		RefID:      "A",
	})
	if err != nil {
		t.Fatal(err)
	}

	if len(frames) != 2 {
		t.Fatalf("expected two datastream series, got %d", len(frames))
	}
	if frames[0].Name != "Air temperature" {
		t.Fatalf("unexpected first series name %q", frames[0].Name)
	}
	if frames[1].Name != "Relative humidity" {
		t.Fatalf("unexpected second series name %q", frames[1].Name)
	}
	if frames[0].Fields[1].Name != "value" {
		t.Fatalf("unexpected value field name %q", frames[0].Fields[1].Name)
	}
	if frames[0].Fields[1].Config == nil {
		t.Fatal("expected unit metadata on temperature value field")
	}
	if got := frames[0].Fields[1].Config.Unit; got != "celsius" {
		t.Fatalf("unexpected temperature Grafana unit %q", got)
	}
	if got := frames[0].Fields[1].Config.DisplayNameFromDS; got != "Air temperature" {
		t.Fatalf("unexpected temperature display name %q", got)
	}
	wantDescription := "degree Celsius\nDefinition: http://unitsofmeasure.org/ucum.html#para-30"
	if got := frames[0].Fields[1].Config.Description; got != wantDescription {
		t.Fatalf("unexpected temperature unit description %q", got)
	}
	if frames[1].Fields[1].Config == nil {
		t.Fatal("expected unit metadata on humidity value field")
	}
	if got := frames[1].Fields[1].Config.Unit; got != "percent" {
		t.Fatalf("unexpected humidity Grafana unit %q", got)
	}
}

func TestTransformExpandedDatastreamsRemainDistinctWhenIDIsNotSelected(t *testing.T) {
	response := &sensorthings.Response{Value: []json.RawMessage{
		json.RawMessage(`{
			"name": "Air temperature",
			"unitOfMeasurement": {"name": "degree Celsius", "symbol": "°C"},
			"Observations": [
				{"phenomenonTime": "2026-07-20T10:00:00Z", "result": 21.5},
				{"phenomenonTime": "2026-07-20T11:00:00Z", "result": 22.0}
			]
		}`),
		json.RawMessage(`{
			"name": "Relative humidity",
			"unitOfMeasurement": {"name": "percent", "symbol": "%"},
			"Observations": [
				{"phenomenonTime": "2026-07-20T10:00:00Z", "result": 61.0},
				{"phenomenonTime": "2026-07-20T11:00:00Z", "result": 60.0}
			]
		}`),
	}}

	frames, err := Transform(response, models.IstSOS4Query{
		Entity: models.EntityDatastreams,
		Expand: []models.ExpandOption{{
			Entity:   models.EntityObservations,
			SubQuery: &models.ExpandSubQuery{Select: []string{"result", "phenomenonTime"}},
		}},
		Select: []string{"name", "unitOfMeasurement"},
		RefID:  "A",
	})
	if err != nil {
		t.Fatal(err)
	}

	if len(frames) != 2 {
		t.Fatalf("expected two Datastream series without selected IDs, got %d", len(frames))
	}
	if frames[0].Name != "Air temperature" || frames[1].Name != "Relative humidity" {
		t.Fatalf("unexpected series names %q and %q", frames[0].Name, frames[1].Name)
	}
}

func TestTransformExpandedDatastreamsPreservesAPIAppliedNameOrder(t *testing.T) {
	response := &sensorthings.Response{Value: []json.RawMessage{
		json.RawMessage(`{
			"@iot.id": 200,
			"name": "Alpha temperature",
			"Observations": [
				{"phenomenonTime": "2026-07-20T10:00:00Z", "result": 21.5},
				{"phenomenonTime": "2026-07-20T11:00:00Z", "result": 22.0}
			]
		}`),
		json.RawMessage(`{
			"@iot.id": 100,
			"name": "Zulu temperature",
			"Observations": [
				{"phenomenonTime": "2026-07-20T10:00:00Z", "result": 18.0},
				{"phenomenonTime": "2026-07-20T11:00:00Z", "result": 18.5}
			]
		}`),
	}}

	frames, err := Transform(response, models.IstSOS4Query{
		Entity:  models.EntityDatastreams,
		OrderBy: []models.OrderByOption{{Property: "name", Direction: "asc"}},
		Expand: []models.ExpandOption{{
			Entity: models.EntityObservations,
		}},
		RefID: "A",
	})
	if err != nil {
		t.Fatal(err)
	}

	if len(frames) != 2 {
		t.Fatalf("expected two ordered Datastream frames, got %d", len(frames))
	}
	if frames[0].Name != "Alpha temperature" || frames[1].Name != "Zulu temperature" {
		t.Fatalf("API name order was not preserved: %q, %q", frames[0].Name, frames[1].Name)
	}
}

func TestTransformCustomDatastreamQueryPreservesAlias(t *testing.T) {
	response := &sensorthings.Response{Value: []json.RawMessage{
		json.RawMessage(`{
			"@iot.id": 172,
			"name": "Air temperature",
			"Observations": [
				{"phenomenonTime": "2026-07-20T10:00:00Z", "result": 21.5},
				{"phenomenonTime": "2026-07-20T11:00:00Z", "result": 22.0}
			]
		}`),
	}}

	frames, err := Transform(response, models.IstSOS4Query{
		Entity:     models.EntityDatastreams,
		Expression: `$expand=Observations($select=result,phenomenonTime;$top=10000)`,
		Alias:      "Outdoor temperature",
	})
	if err != nil {
		t.Fatal(err)
	}

	if len(frames) != 1 {
		t.Fatalf("expected one datastream series, got %d", len(frames))
	}
	if frames[0].Name != "Outdoor temperature" {
		t.Fatalf("unexpected aliased series name %q", frames[0].Name)
	}
	if got := frames[0].Fields[1].Config.DisplayNameFromDS; got != "Outdoor temperature" {
		t.Fatalf("unexpected aliased field display name %q", got)
	}
}

func TestGrafanaUnitUsesCustomSuffixForSensorThingsUnit(t *testing.T) {
	if got := grafanaUnit("µg/m³"); got != "suffix:µg/m³" {
		t.Fatalf("unexpected custom Grafana unit %q", got)
	}
}

func TestTransformLocationsExposeLatLonForGeomap(t *testing.T) {
	response := &sensorthings.Response{Value: []json.RawMessage{
		json.RawMessage(`{"@iot.id":1,"name":"point","location":{"type":"Point","coordinates":[8.95,46.0]}}`),
		json.RawMessage(`{"@iot.id":2,"name":"line","location":{"type":"LineString","coordinates":[[8,46],[10,48]]}}`),
	}}

	frames, err := Transform(response, models.IstSOS4Query{Entity: models.EntityLocations, RefID: "A"})
	if err != nil {
		t.Fatal(err)
	}
	lat, _ := frames[0].FieldByName("latitude")
	lon, _ := frames[0].FieldByName("longitude")
	if lat == nil || lon == nil {
		t.Fatal("expected latitude and longitude fields")
	}
	if *lat.At(0).(*float64) != 46.0 || *lon.At(0).(*float64) != 8.95 {
		t.Fatalf("unexpected point coordinates %v %v", *lat.At(0).(*float64), *lon.At(0).(*float64))
	}
	if *lat.At(1).(*float64) != 47 || *lon.At(1).(*float64) != 9 {
		t.Fatalf("unexpected line center %v %v", *lat.At(1).(*float64), *lon.At(1).(*float64))
	}
}

func TestTransformThingsWithLocationsAndLatestObservationsForGeomap(t *testing.T) {
	response := &sensorthings.Response{Value: []json.RawMessage{
		json.RawMessage(`{"@iot.id":1,"name":"station","Locations":[{"location":{"type":"Point","coordinates":[8.95,46.0]}}],
			"Datastreams":[{"name":"temp","unitOfMeasurement":{"symbol":"°C"},"ObservedProperty":{"name":"Air temperature"},"Observations":[{"result":21.5,"phenomenonTime":"2026-01-02T03:04:05Z"}]}]}`),
	}}

	frames, err := Transform(response, models.IstSOS4Query{
		Entity:     models.EntityThings,
		Expression: "/Things?$expand=Locations,Datastreams($expand=Observations($top=1))",
		RefID:      "A",
	})
	if err != nil {
		t.Fatal(err)
	}
	frame := frames[0]
	if field, _ := frame.FieldByName("observed_property"); field == nil || field.At(0).(string) != "Air temperature" {
		t.Fatalf("unexpected observed_property field %v", field)
	}
	for name, want := range map[string]float64{"latitude": 46.0, "longitude": 8.95, "result": 21.5} {
		field, _ := frame.FieldByName(name)
		if field == nil || *field.At(0).(*float64) != want {
			t.Fatalf("unexpected %s field %v", name, field)
		}
	}
}

func TestGeometryCenterConvertsSwissLV95(t *testing.T) {
	// swisstopo reference point: Bern old observatory.
	lat, lon, ok := geometryCenter(map[string]any{
		"type":        "Point",
		"crs":         map[string]any{"type": "name", "properties": map[string]any{"name": "EPSG:2056"}},
		"coordinates": []any{json.Number("2600000"), json.Number("1200000")},
	})
	if !ok || lat < 46.9510 || lat > 46.9512 || lon < 7.4385 || lon > 7.4387 {
		t.Fatalf("unexpected WGS84 coordinates %v %v", lat, lon)
	}
}

func TestGeometryCenterHandlesLV03MislabelledAsLV95(t *testing.T) {
	lat, lon, ok := geometryCenter(map[string]any{
		"type":        "Point",
		"crs":         map[string]any{"type": "name", "properties": map[string]any{"name": "EPSG:2056"}},
		"coordinates": []any{json.Number("600000"), json.Number("200000")},
	})
	if !ok || lat < 46.9510 || lat > 46.9512 || lon < 7.4385 || lon > 7.4387 {
		t.Fatalf("unexpected WGS84 coordinates %v %v", lat, lon)
	}
}
