using System.Text.Json;
using Amazon.Lambda.Core;
using Amazon.Lambda.Serialization.SystemTextJson;

[assembly: LambdaSerializer(typeof(DefaultLambdaJsonSerializer))]

namespace Api;

public class Messages
{
    public object List(JsonElement request) => new
    {
        statusCode = 200,
        body = Shared.Greeting.Format(request.GetProperty("routeKey").GetString())
    };

    public object Create(JsonElement request) => new
    {
        statusCode = 201,
        body = Shared.Greeting.Format(request.GetProperty("routeKey").GetString())
    };
}
