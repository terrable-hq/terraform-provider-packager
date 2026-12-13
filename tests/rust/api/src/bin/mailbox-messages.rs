use lambda_http::{run, service_fn, Error, Request, Response};

#[tokio::main(flavor = "current_thread")]
async fn main() -> Result<(), Error> {
    run(service_fn(|event: Request| async move {
        let body = format!("{} {} from Rust", event.method(), event.uri().path());
        Ok::<_, Error>(
            Response::builder()
                .header("content-type", "text/plain")
                .body(body)?,
        )
    }))
    .await
}
