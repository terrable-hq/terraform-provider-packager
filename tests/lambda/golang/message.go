package main

import "github.com/aws/aws-lambda-go/events"

func messages(event events.APIGatewayV2HTTPRequest) (events.APIGatewayV2HTTPResponse, error) {
	request := event.RequestContext.HTTP
	return events.APIGatewayV2HTTPResponse{
		StatusCode: 200,
		Body:       request.Method + " " + request.Path + " from Go",
	}, nil
}
