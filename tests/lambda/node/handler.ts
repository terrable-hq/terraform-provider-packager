import { message } from "./message.js";

type Event = { requestContext: { http: { method: string; path: string } } };

export const handler = async (event: Event) => {
  const { method, path } = event.requestContext.http;
  return { statusCode: 200, body: message(method, path) };
};
