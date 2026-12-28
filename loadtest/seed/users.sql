-- The users of make load: 2000 active accounts, load-1@example.com to
-- load-2000@example.com, all with the password Load-test-123 (the
-- PASSWORD of loadtest/k6/auth.js), hashed with bcrypt at the cost of the app.
-- The seed service of loadtest/compose.yaml runs it after the migrations, on
-- the database of the stack alone; it adds only the users missing, so it runs
-- again on each make load. The SQL is the same on PostgreSQL, MySQL and
-- MariaDB.
INSERT INTO users (first_name, last_name, email, user_active, password)
SELECT 'Load', CONCAT('User ', n), CONCAT('load-', n, '@example.com'), TRUE,
       '$2a$12$Dg.8hURTsXbQLKFOvJzXwOleE3ikY39Nids2E7CSAy0bnOWe6JtbW'
FROM (
    SELECT units.d + 10 * tens.d + 100 * hundreds.d + 1000 * thousands.d + 1 AS n
    FROM (SELECT 0 AS d UNION ALL SELECT 1 UNION ALL SELECT 2 UNION ALL SELECT 3 UNION ALL SELECT 4
          UNION ALL SELECT 5 UNION ALL SELECT 6 UNION ALL SELECT 7 UNION ALL SELECT 8 UNION ALL SELECT 9) units
    CROSS JOIN (SELECT 0 AS d UNION ALL SELECT 1 UNION ALL SELECT 2 UNION ALL SELECT 3 UNION ALL SELECT 4
          UNION ALL SELECT 5 UNION ALL SELECT 6 UNION ALL SELECT 7 UNION ALL SELECT 8 UNION ALL SELECT 9) tens
    CROSS JOIN (SELECT 0 AS d UNION ALL SELECT 1 UNION ALL SELECT 2 UNION ALL SELECT 3 UNION ALL SELECT 4
          UNION ALL SELECT 5 UNION ALL SELECT 6 UNION ALL SELECT 7 UNION ALL SELECT 8 UNION ALL SELECT 9) hundreds
    CROSS JOIN (SELECT 0 AS d UNION ALL SELECT 1 UNION ALL SELECT 2 UNION ALL SELECT 3 UNION ALL SELECT 4
          UNION ALL SELECT 5 UNION ALL SELECT 6 UNION ALL SELECT 7 UNION ALL SELECT 8 UNION ALL SELECT 9) thousands
) numbers
WHERE n <= 2000
  AND NOT EXISTS (SELECT 1 FROM users u WHERE u.email = CONCAT('load-', numbers.n, '@example.com'));
