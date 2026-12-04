//! Ingest 可执行文件入口和子命令分发。

mod cli;
mod startup;

use std::{error::Error, path::PathBuf, process::ExitCode};

use clap::{Parser, Subcommand};
use serde_json::json;
use spx_ingest::{config::Config, repository::Repository, repository::event_store::render_ddl};

use self::cli::check_rule::{CheckRule, check_rule};

#[derive(Parser)]
#[command(version)]
struct Cli {
    #[arg(long, global = true)]
    config: Option<PathBuf>,
    #[command(subcommand)]
    command: Command,
}

#[derive(Subcommand)]
enum Command {
    /// Compile a parsing rule and verify local samples against the event catalog.
    CheckRule(CheckRule),
    /// Run the Ingest HTTP service.
    Serve,
    /// Validate the service configuration.
    CheckConfig {
        #[arg(long)]
        print_endpoints: bool,
    },
    /// Apply the Ingest PostgreSQL migrations.
    Migrate,
    /// Check whether PostgreSQL can accept the Ingest migrations without mutating it.
    CheckDatabase,
    /// Write the Event table DDL to stdout.
    EventDdl,
    /// Install or verify the ClickHouse Event schema.
    MigrateEventStore,
    /// Verify the ClickHouse Event schema and archive role.
    CheckEventStore,
    /// Validate the archive process configuration.
    CheckStoreConfig,
    /// Check access to the configured platform topics and their retention period.
    CheckKafka {
        #[arg(long)]
        store: bool,
    },
    /// Create the platform's Event and diagnostic topics.
    InitEventTopics,
    /// Read the Event topic and write confirmed batches to ClickHouse.
    StoreEvents,
}

#[tokio::main]
async fn main() -> ExitCode {
    match run(Cli::parse()).await {
        Ok(true) => ExitCode::SUCCESS,
        Ok(false) => ExitCode::FAILURE,
        Err(error) => {
            eprintln!("{error}");
            ExitCode::FAILURE
        }
    }
}

async fn run(cli: Cli) -> Result<bool, Box<dyn Error>> {
    let command = match cli.command {
        Command::CheckRule(args) => return check_rule(args),
        Command::EventDdl => {
            print!("{}", render_ddl()?);
            return Ok(true);
        }
        command => command,
    };
    let config = Config::load(cli.config.as_deref())?;
    let mut log = config.logging.settings()?;
    let _log_writer = match command {
        Command::Serve => spx_logging::init(log, "ingest")?,
        Command::StoreEvents => {
            // 归档进程独立轮转日志文件，避免与接入进程争用同一路径。
            log.file = log.file.map(|path| path.with_extension("store.log"));
            spx_logging::init(log, "ingest")?
        }
        _ => None,
    };

    match command {
        Command::Serve => startup::serve(config).await?,
        Command::CheckConfig { print_endpoints } => {
            let address = startup::check_config(&config)?;
            if print_endpoints {
                println!("{}", json!({"public_addr":address,"scheme":"http"}));
            }
        }
        Command::Migrate => {
            Repository::new(config.postgresql.pool().await?)
                .migrate()
                .await?
        }
        Command::CheckDatabase => {
            Repository::new(config.postgresql.pool().await?)
                .check_migration_base()
                .await?
        }
        Command::MigrateEventStore => config.clickhouse.store()?.migrate().await?,
        Command::CheckEventStore => {
            let store = config.clickhouse.store()?;
            store.check_schema().await?;
            store.check_permissions().await?;
            store.check_source_permissions().await?;
        }
        Command::CheckStoreConfig => startup::check_store_config(&config)?,
        Command::CheckKafka { store } => spx_ingest::kafka::admin::check(&config, store).await?,
        Command::InitEventTopics => spx_ingest::kafka::admin::init(&config).await?,
        Command::StoreEvents => startup::store_events(config).await?,
        Command::CheckRule(_) | Command::EventDdl => unreachable!(),
    }
    Ok(true)
}
