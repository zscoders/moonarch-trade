FROM python:3.12-slim-bookworm
COPY probe.py /app/probe.py
RUN mkdir /evidence && chown 65534:65534 /evidence
USER 65534:65534
ENTRYPOINT ["python", "-B", "/app/probe.py"]
CMD ["soak"]
