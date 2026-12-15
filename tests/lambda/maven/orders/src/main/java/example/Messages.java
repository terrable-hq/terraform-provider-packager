package example;

import java.util.Map;
import org.apache.commons.lang3.StringUtils;

public class Messages {
    public Map<String, Object> list(Map<String, Object> event) {
        String route = StringUtils.trim((String) event.get("routeKey"));
        return Map.of("statusCode", 200, "body", route + " from " + Greeting.language());
    }
}
