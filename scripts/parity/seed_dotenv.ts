// Loads the community dev API's env files (same as tests' dotenv_helper).
// Imported first by seed.ts so DB/API env vars exist before @api_shared/db.
import dotenv from "dotenv";
import path from "path";

const EXPRESS_DIR = path.resolve(
  __dirname,
  "../../public/app/api/runtimes/express"
);
dotenv.config({ path: path.join(EXPRESS_DIR, ".env") });
dotenv.config({ path: path.join(EXPRESS_DIR, ".community.env") });
