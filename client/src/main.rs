mod api;
mod cli;
mod commands;
mod config;
mod error;
mod output;
mod scan;
mod state;

use clap::Parser;
use cli::{Cli, Command};

fn main() {
    let cli = Cli::parse();
    let result = match &cli.command {
        Command::Init { .. } => commands::init(&cli),
        Command::Up { dir, force, .. } => commands::up(&cli, dir, *force),
        Command::Down { dir, seq, .. } => commands::down(&cli, dir, *seq),
        Command::Report { dir, .. } => commands::report(&cli, dir.as_deref()),
    };
    if let Err(error) = result {
        output::error(&cli, &error);
        std::process::exit(error.exit_code());
    }
}
