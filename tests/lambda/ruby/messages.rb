require_relative "lib/formatting"

def handler(event:, context:)
  request = event.fetch("requestContext").fetch("http")
  { statusCode: 200, body: message(request) }
end
