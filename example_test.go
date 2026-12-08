package splicewire_test

import (
	"context"
	"errors"
	"fmt"

	splicewire "github.com/splicewire/go-connector"
	"github.com/splicewire/go-connector/api"
	"github.com/splicewire/go-connector/runtime"
)

// These are the README's examples of the generated client. go test compiles and runs them,
// through a Recorder. They name services of the API this module is committed for, so this is the
// one file of the root that changes when one of those services does.

func Example() {
	recorder := runtime.NewRecorder()
	recorder.Answer(runtime.JSONResponse(200, map[string]any{
		"data": []map[string]any{{"id": "t1", "name": "First"}},
	}))

	client, err := splicewire.New(
		"https://api.example.test",
		splicewire.WithToken("test-token"),
		splicewire.WithHTTPClient(recorder),
	)
	if err != nil {
		fmt.Println(err)
		return
	}

	tags, err := client.Tags.ListTag(context.Background(), api.TagsListTagInput{
		PerPage: runtime.Ptr[int64](50),
		Filter:  map[string]string{"name": "First"},
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, tag := range tags {
		fmt.Println(tag.ID, tag.Name)
	}

	sent, _ := recorder.Last()
	fmt.Println(sent.Method(), sent.Path())
	fmt.Println(sent.Query())
	fmt.Println(sent.Header("Authorization"))
	// Output:
	// t1 First
	// GET /beam/taxonomy/tags
	// [{perPage 50} {filter[name] First}]
	// Bearer test-token
}

func Example_request() {
	recorder := runtime.NewRecorder()
	recorder.Answer(runtime.JSONResponse(200, map[string]any{"data": []any{}}))

	client, err := splicewire.New("https://api.example.test", splicewire.WithHTTPClient(recorder))
	if err != nil {
		fmt.Println(err)
		return
	}

	// Every request has a function that returns it unsent.
	request := api.TagsListTagRequest(api.TagsListTagInput{Page: runtime.Ptr[int64](2)})
	fmt.Println(request.Method(), request.Path(), request.Query())

	response, err := client.Do(context.Background(), request)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(response.Status, response.Text())

	// A request the generated half does not cover is built by hand and sent the same way.
	request = runtime.NewRequest(runtime.MethodGet, "/beam/taxonomy/tags")
	runtime.Query(request, "page", 3)
	if _, err := client.Do(context.Background(), request); err != nil {
		fmt.Println(err)
		return
	}

	sent, _ := recorder.Last()
	fmt.Println(sent.Method(), sent.URL())
	// Output:
	// GET /beam/taxonomy/tags [{page 2}]
	// 200 {"data":[]}
	// GET https://api.example.test/beam/taxonomy/tags?page=3
}

func Example_refusal() {
	recorder := runtime.NewRecorder()
	recorder.Answer(runtime.JSONResponse(422, map[string]any{
		"code":           "binding_absent",
		"detail":         "No Arranger is bound for this tenant.",
		"stage":          nil,
		"attempts":       nil,
		"refusal_reason": nil,
		"members":        []any{},
	}))
	recorder.Answer(runtime.NewResponse(503, []byte("down for a moment")))
	recorder.Fail(errors.New("the line went dead"))

	client, err := splicewire.New(
		"https://api.example.test",
		splicewire.WithToken("test-token"),
		splicewire.WithHTTPClient(recorder),
	)
	if err != nil {
		fmt.Println(err)
		return
	}

	for range 3 {
		_, err := client.Compositions.Augmentation(
			context.Background(),
			"c1",
			api.CompositionsAugmentationCompositionInput{},
		)

		var failure *runtime.Error
		var refused *api.AugmentationErrorDataCfe0392f
		switch {
		case errors.As(err, &refused):
			fmt.Println("refused:", refused.Code == api.AugmentationErrorCode1dbbf543BindingAbsent, refused.Detail)
		case errors.As(err, &failure) && failure.Response != nil:
			fmt.Println(failure.Kind, failure.Status(), failure.Response.Text())
		case err != nil:
			// No response arrived, so there is none to read. The text is safe to log.
			fmt.Println(err)
		}
	}
	// Output:
	// refused: true No Arranger is bound for this tenant.
	// API 503 down for a moment
	// splicewire: the request did not complete
}

func ExampleNewGuest() {
	recorder := runtime.NewRecorder()
	recorder.Answer(runtime.JSONResponse(200, map[string]any{"data": []any{}}))

	client, err := splicewire.NewGuest(
		"https://acme.example.test",
		"guest-token",
		splicewire.WithHTTPClient(recorder),
	)
	if err != nil {
		fmt.Println(err)
		return
	}

	if _, err := client.Tags.ListTag(context.Background(), api.TagsListTagInput{}); err != nil {
		fmt.Println(err)
		return
	}

	sent, _ := recorder.Last()
	fmt.Println(sent.URL())
	fmt.Println(sent.Header("X-Guest-Token"), sent.HasHeader("Authorization"))
	// Output:
	// https://acme.example.test/beam/taxonomy/tags
	// guest-token false
}
