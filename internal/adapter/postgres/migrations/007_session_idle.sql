-- Panel sessions expire after inactivity: 30 minutes for administrators,
-- 2 hours for members, and never later than 12 hours after sign-in.
ALTER TABLE sessions ADD COLUMN created timestamptz NOT NULL DEFAULT now();
ALTER TABLE sessions ALTER COLUMN expires SET DEFAULT now()+interval '30 minutes';
CREATE FUNCTION session_deadline(created timestamptz, role text) RETURNS timestamptz
 LANGUAGE sql STABLE AS $$
 SELECT least(created+interval '12 hours',
  now()+CASE WHEN role='admin' THEN interval '30 minutes' ELSE interval '2 hours' END)
$$;
