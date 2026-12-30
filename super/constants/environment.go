package constants

const App_env = "APP_ENV"
const APP_Debug = "APP_DEBUG"
const APP_Key = "APP_KEY"
const APP_URL = "APP_URL"
const APP_PORT = "APP_PORT"
const Dev = "dev"
const Prod = "prod"

const DB_CONNECTION = "DB_CONNECTION"
const DB_PATH = "DB_PATH"
const DB_HOST = "DB_HOST"
const DB_PORT = "DB_PORT"               // Postgres; 5432 when it is empty
const DB_SSLMODE = "DB_SSLMODE"         // Postgres; disable when it is empty, and verify-full is the safe one
const DB_SSLROOTCERT = "DB_SSLROOTCERT" // Postgres; a file with the certificate authority, when it isn't a public one
const DB_USER = "DB_USER"
const DB_PASS = "DB_PASS"
const DB_DATABASE = "DB_DATABASE"
const DB_ENCRYPTION_KEYS = "DB_ENCRYPTION_KEYS"
const DB_SLOW_QUERY_MS = "DB_SLOW_QUERY_MS"         // log queries that take this long; 500 when it is empty, 0 for never
const DB_ANSWER_TIMEOUT_MS = "DB_ANSWER_TIMEOUT_MS" // how long Postgres may take to answer; 30000 when it is empty, 0 for no limit
const DB_MIGRATION_DEFAULT_FILE_PATH = "./internal/database/migrations/scripts/"

const LOG_FORMAT = "LOG_FORMAT" // json or text; like the log package when it is empty
const LOG_LEVEL = "LOG_LEVEL"   // debug, info, warn or error; info when it is empty

// Sessions keys
const Session_info = "session_info"
const Errors = "errors"
const Flash = "flash"
const Old = "old"
const OldIncomplete = "old_incomplete" // set when some of the old input had no room in the cookie
