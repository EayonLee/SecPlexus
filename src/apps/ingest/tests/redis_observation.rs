use chrono::Utc;
use redis::AsyncCommands;
use spx_ingest::observation::{Observation, ObservationEvent, keys};
use uuid::Uuid;

#[tokio::test]
#[ignore = "requires SPX_TEST_REDIS_URL"]
async fn instances_share_http_limits_and_report_confirmed_traffic() {
    let url = std::env::var("SPX_TEST_REDIS_URL").expect("isolated Redis endpoint");
    let first = Observation::connect(&url)
        .await
        .expect("first Redis connection");
    let second = Observation::connect(&url)
        .await
        .expect("second Redis connection");
    let input = Uuid::new_v4();
    let minute = Utc::now().timestamp().div_euclid(60);
    let ready = first.ping().await && second.ping().await;
    let first_request = first.allow(input, 0.01, 1).await;
    let second_request = second.allow(input, 0.01, 1).await;

    first.record(input, ObservationEvent::Received);
    first.record(input, ObservationEvent::Parsed);
    first.record(input, ObservationEvent::Partial);
    second.record(input, ObservationEvent::Confirmed);
    let flushed = first.flush().await && second.flush().await;
    let traffic = second.traffic(input).await;

    let mut cleanup = redis::Client::open(url)
        .expect("cleanup Redis client")
        .get_multiplexed_async_connection()
        .await
        .expect("cleanup Redis connection");
    let keys = [
        keys::rate_limit(input),
        keys::traffic(input, minute),
        keys::traffic(input, minute + 1),
    ];
    cleanup
        .del::<_, usize>(&keys)
        .await
        .expect("remove owned Redis keys");

    assert!(ready && flushed);
    assert_eq!((first_request, second_request), (Some(true), Some(false)));
    let traffic = traffic.expect("observation data");
    assert_eq!(
        (traffic.received, traffic.parsed, traffic.confirmed),
        (1, 1, 1)
    );
    assert_eq!(traffic.partial, 1);
    assert!(traffic.last_received.is_some());
    assert!(traffic.last_confirmed.is_some());
}
