import orjson
from toolz import get_in

from lib.formatting import message


def handler(event, context):
    request = get_in(["requestContext", "http"], event)
    payload = orjson.loads(event.get("body") or "{}")
    return {"statusCode": 200, "body": message(request, payload.get("name", "Python"))}
