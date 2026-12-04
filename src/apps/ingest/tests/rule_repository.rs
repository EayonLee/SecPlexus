use std::str::FromStr;

use serde_json::json;
use spx_ingest::repository::{NewRule, Repository, RepositoryError};
use sqlx::{Connection, PgConnection, PgPool, postgres::PgConnectOptions};
use uuid::Uuid;

#[tokio::test]
#[ignore = "requires SPX_TEST_POSTGRESQL_URL"]
async fn new_schema_enforces_versions_and_queues_committed_audit_facts() {
    let url = std::env::var("SPX_TEST_POSTGRESQL_URL").expect("isolated test endpoint");
    let opts = PgConnectOptions::from_str(&url).unwrap();
    let mut admin = PgConnection::connect_with(&opts)
        .await
        .expect("test connection");
    let database = format!("spx_it_{}", Uuid::new_v4().simple());
    let create = format!("CREATE DATABASE \"{database}\"");
    sqlx::query(sqlx::AssertSqlSafe(create))
        .execute(&mut admin)
        .await
        .unwrap();
    let pool = PgPool::connect_with(opts.database(&database))
        .await
        .unwrap();
    let repository = Repository::new(pool.clone());
    let result = async {
        repository.check_migration_base().await?;
        sqlx::query("CREATE SCHEMA ingest").execute(&pool).await?;
        assert!(matches!(
            repository.check_migration_base().await,
            Err(RepositoryError::LegacySchema)
        ));
        assert!(matches!(
            repository.migrate().await,
            Err(RepositoryError::LegacySchema)
        ));
        sqlx::query("DROP SCHEMA ingest").execute(&pool).await?;
        repository.migrate().await?;
        repository.migrate().await?;
        repository.check_migration_base().await?;
        #[derive(serde::Deserialize)]
        struct Template {
            id: Uuid,
            protocol: String,
            samples: Vec<String>,
        }
        let templates: Vec<Template> =
            serde_json::from_str(include_str!("../schema/parsing_rules/builtin.json")).unwrap();
        assert_eq!(
            repository.rule_count("", true, &[]).await?,
            i64::try_from(templates.len()).unwrap()
        );
        for template in &templates {
            let installed = repository.get_rule(template.id).await?.unwrap();
            assert!(installed.builtin);
            assert_eq!(
                installed.input_protocol.as_deref(),
                Some(template.protocol.as_str())
            );
            assert!(!installed.definition.output_mappings.is_empty());
            assert_eq!(installed.samples.len(), template.samples.len());
            assert_eq!(
                installed.version, 1,
                "reapplying the same content is idempotent"
            );
        }
        let builtin = repository.get_rule(templates[0].id).await?.unwrap();
        sqlx::query("UPDATE ingest.parsing_rules SET description = $2 WHERE id = $1")
            .bind(builtin.id)
            .bind("An earlier release")
            .execute(&pool)
            .await?;
        repository.migrate().await?;
        repository.migrate().await?;
        let updated = repository.get_rule(builtin.id).await?.unwrap();
        assert_eq!(updated.version, 2);
        assert_eq!(updated.description, builtin.description);
        let id = Uuid::new_v4();
        let audit = json!({"request_id":"test-rule-write","action":"ingest.parsing_rule.write"});
        let form = NewRule {
            name: " Example rule ".into(),
            vendor_name: "Example vendor".into(),
            product_name: "Example product".into(),
            description: Some("".into()),
            definition: serde_json::from_value(json!({
                "parser":{"type":"vrl","source":". = {\"fields\":parse_json!(.message)}"},
                "event_contract_version":"v1","output_mappings":[{"class_uid":0,"fields":[]}]
            }))
            .unwrap(),
            samples: vec!["{}".into()],
        };
        let first = repository.create_rule(id, &form, &audit).await?;
        assert_eq!(repository.get_rule(id).await?.as_ref(), Some(&first));
        assert_eq!(first.name, "Example rule");
        assert_eq!(first.version, 1);
        assert_eq!(
            repository
                .list_rules("vendor", 20, 0, false, &[])
                .await?
                .len(),
            1
        );
        assert!(matches!(
            repository.create_rule(Uuid::new_v4(), &form, &audit).await,
            Err(RepositoryError::Conflict)
        ));

        let next = repository.update_rule(id, 1, &form, &audit).await?;
        assert_eq!(next.version, 2);
        assert!(matches!(
            repository.update_rule(id, 1, &form, &audit).await,
            Err(RepositoryError::Conflict)
        ));
        repository.delete_rule(id, 2, &audit).await?;
        assert_eq!(repository.get_rule(id).await?, None);
        let audited = sqlx::query_scalar::<_, i64>("SELECT count(*) FROM ingest.audit_outbox")
            .fetch_one(&pool)
            .await?;
        assert_eq!(audited, 3);
        Ok::<_, RepositoryError>(())
    }
    .await;
    pool.close().await;
    let drop = format!("DROP DATABASE \"{database}\"");
    sqlx::query(sqlx::AssertSqlSafe(drop))
        .execute(&mut admin)
        .await
        .unwrap();
    result.unwrap();
}
