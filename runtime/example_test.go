package runtime_test

import (
	"context"
	"errors"
	"fmt"

	"github.com/splicewire/go-connector/runtime"
)

// These are the README's examples. go test compiles and runs them, through a Recorder.

type exampleTag struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type exampleConflict struct {
	Code string `json:"code"`
}

func (c *exampleConflict) Error() string { return "conflict: " + c.Code }

func Example() {
	recorder := runtime.NewRecorder()
	recorder.Answer(runtime.JSONResponse(200, map[string]any{
		"data": []map[string]any{{"id": "t1", "name": "First"}},
	}))

	client, err := runtime.New(
		"https://api.example.test",
		runtime.WithToken("test-token"),
		runtime.WithHTTPClient(recorder),
	)
	if err != nil {
		fmt.Println(err)
		return
	}

	request := runtime.NewRequest(runtime.MethodGet, "/beam/taxonomy/tags")
	runtime.Query(request, "page", 2)

	response, err := client.Do(context.Background(), request)
	if err != nil {
		fmt.Println(err)
		return
	}
	tags, err := runtime.DataList[exampleTag](response)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(response.Status, tags[0].ID, tags[0].Name)

	sent, _ := recorder.Last()
	fmt.Println(sent.Method(), sent.URL())
	fmt.Println(sent.Header("Authorization"))
	// Output:
	// 200 t1 First
	// GET https://api.example.test/beam/taxonomy/tags?page=2
	// Bearer test-token
}

func ExampleNewGuest() {
	recorder := runtime.NewRecorder()

	client, err := runtime.NewGuest("https://acme.example.test", "guest-token", runtime.WithHTTPClient(recorder))
	if err != nil {
		fmt.Println(err)
		return
	}
	if _, err := client.Do(context.Background(), runtime.NewRequest(runtime.MethodGet, "/beam/taxonomy/tags")); err != nil {
		fmt.Println(err)
		return
	}

	sent, _ := recorder.Last()
	fmt.Println(sent.Header("X-Guest-Token"), sent.HasHeader("Authorization"))
	// Output:
	// guest-token false
}

func ExampleError() {
	recorder := runtime.NewRecorder()
	recorder.Answer(runtime.JSONResponse(409, map[string]any{"code": "taken"}))
	recorder.Answer(runtime.NewResponse(503, []byte("down for a moment")))
	recorder.Fail(errors.New("the line went dead"))

	client, err := runtime.New("https://api.example.test", runtime.WithHTTPClient(recorder))
	if err != nil {
		fmt.Println(err)
		return
	}

	for range 3 {
		request := runtime.NewRequest(runtime.MethodPost, "/beam/taxonomy/tags")
		request.Member("name", "First")
		request.Refusal(runtime.RefusalOf[exampleConflict](409, "code"))

		_, err := client.Do(context.Background(), request)

		var failure *runtime.Error
		var conflict *exampleConflict
		switch {
		case errors.As(err, &conflict):
			fmt.Println("refused:", conflict.Code)
		case errors.As(err, &failure) && failure.Response != nil:
			fmt.Println(failure.Kind, failure.Status(), failure.Response.Text())
		case err != nil:
			// No response arrived, so there is none to read. The text is safe to log.
			fmt.Println(err)
		}
	}
	// Output:
	// refused: taken
	// API 503 down for a moment
	// splicewire: the request did not complete
}
