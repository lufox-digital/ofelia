- In the web UI, the edit form no longer opens with the values of a deleted job. This happened
  in the seconds before the page had loaded the job list again. Saving the form created the
  deleted job again, or overwrote a new job with the same name. A form that is open for a job is
  cleared when that job is deleted on the page
- In the web UI, a request for the job list ends when no answer begins within 20 seconds. After
  two such requests, the page says that the dashboard is not updating and why. Before, they took
  all connections of the browser to the server, and then a save got no answer either
