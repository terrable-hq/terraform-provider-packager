package example;

import com.amazonaws.services.lambda.runtime.Context;
import com.amazonaws.services.lambda.runtime.RequestHandler;
import java.util.Map;
import org.apache.commons.lang3.StringUtils;

public class Messages implements RequestHandler<Map<String, Object>, Map<String, Object>> {
    @Override
    public Map<String, Object> handleRequest(Map<String, Object> event, Context context) {
        String route = StringUtils.trim((String) event.get("routeKey"));
        return Map.of("statusCode", 200, "body", route + " from " + Greeting.language());
    }
}
