#!/bin/sh
# Apply pending migrations, then exec the API (or the Railway start command).
# Production keeps AUTO_MIGRATE=false in the Go process (config.Validate forbids
# in-process migrate), so a deploy carrying a new migration used to need a
# manual cmd/migrate run first, or the new code ran against the old schema.
# Running migrate on boot, as MES does, keeps schema and code in step.
set -eu
/app/migrate
if [ "$#" -eq 0 ]; then
  exec /app/dms
fi
exec "$@"
