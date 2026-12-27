- In the web UI, a job can be saved while the page still loads the job list after the last save.
  Before, the page refused the save with "A save is still in progress". If the request for the
  list got no answer, it refused every save until the page was loaded again
